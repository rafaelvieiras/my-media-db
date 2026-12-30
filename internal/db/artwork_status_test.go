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

func TestMigration0036ResetsFalseEmptyTVArtwork(t *testing.T) {
	d := openTest(t)
	ctx := context.Background()
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := d.MigrateDown(ctx); err != nil { // back to 35
		t.Fatalf("MigrateDown: %v", err)
	}
	seed := []struct {
		id, entityType, status string
	}{
		{"tv-no-tvdb", "tv", "empty"},
		{"tv-with-tvdb", "tv", "empty"},
		{"movie-no-tvdb", "movie", "empty"},
		{"tv-found", "tv", "found"},
	}
	for _, row := range seed {
		if _, err := d.Write.ExecContext(ctx,
			`INSERT INTO entity (id, type, title, artwork_checked_at, artwork_status) VALUES (?, ?, 'T', '2026-12-30T00:00:00Z', ?)`,
			row.id, row.entityType, row.status); err != nil {
			t.Fatalf("insert %s: %v", row.id, err)
		}
	}
	if _, err := d.Write.ExecContext(ctx,
		`UPDATE entity SET external_ids_json = '{"tvdb":"71663"}' WHERE id = 'tv-with-tvdb'`); err != nil {
		t.Fatalf("set tvdb: %v", err)
	}
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO entity (id, type, title, artwork_checked_at, artwork_status, external_ids_json) VALUES ('tv-empty-tvdb', 'tv', 'T', '2026-12-30T00:00:00Z', 'empty', '{"tvdb":""}')`); err != nil {
		t.Fatalf("insert empty tvdb: %v", err)
	}
	if err := d.Migrate(ctx); err != nil { // applies 0036
		t.Fatalf("Migrate up 36: %v", err)
	}
	wantNull := map[string]bool{"tv-no-tvdb": true, "tv-empty-tvdb": true, "tv-with-tvdb": false, "movie-no-tvdb": false, "tv-found": false}
	for id, wantNull := range wantNull {
		var checked, status sql.NullString
		if err := d.Read.QueryRowContext(ctx, `SELECT artwork_checked_at, artwork_status FROM entity WHERE id = ?`, id).Scan(&checked, &status); err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		if wantNull && (checked.Valid || status.Valid) {
			t.Errorf("%s = (%v,%v), want both NULL", id, checked, status)
		}
		if !wantNull && (!checked.Valid || !status.Valid) {
			t.Errorf("%s = (%v,%v), want preserved", id, checked, status)
		}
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
