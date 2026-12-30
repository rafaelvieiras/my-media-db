package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
)

// Tests of the BATCH PATH of the catalog completeness:
// RecalcularCompletudeCatalogacao writes the cache (entity_catalog_completeness)
// that the listing/`/members` read -- see the long note in completeness.go about
// why the listing does not compute it live.

// TestRecalcularCompletudeCatalogacaoGravaLinhaPorEntity covers the central criterion:
// RecalcularCompletudeCatalogacao writes one row per NON-DRAFT entity in
// entity_catalog_completeness (skipping drafts), and the listing
// (GET /api/v1/entities) starts returning a non-null catalog_completeness
// for them, read from the cache.
func TestRecalcularCompletudeCatalogacaoGravaLinhaPorEntity(t *testing.T) {
	h, d := setupEntitiesServer(t)
	corpo := catalogCompletenessSettings{"movie": {Description: true}}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", corpo); rec.Code != http.StatusOK {
		t.Fatalf("PUT settings status = %d (corpo=%s)", rec.Code, rec.Body.String())
	}

	semearEntity(t, d, "m1", "movie", "Sem sinopse")
	semearEntity(t, d, "m2", "movie", "Com sinopse")
	if _, err := escrita(t, d).AtualizarEntity(context.Background(), sqlcgen.AtualizarEntityParams{
		ID: "m2", Type: "movie", Title: "Com sinopse", Status: "cataloged",
		Description: nsOf("Uma sinopse"),
	}); err != nil {
		t.Fatalf("AtualizarEntity m2: %v", err)
	}
	semearEntity(t, d, "d1", "movie", "Draft")
	definirStatus(t, d, "d1", "draft")
	// "collection" is not in the config: the sweep must neither evaluate it nor
	// write a cache row for it.
	semearEntity(t, d, "col1", "collection", "Coleção")

	s := New("v-teste", d)
	avaliados, incompletos, err := s.RecalcularCompletudeCatalogacao(context.Background(), nil)
	if err != nil {
		t.Fatalf("RecalcularCompletudeCatalogacao: %v", err)
	}
	// m1 (incomplete) + m2 (complete) = 2; d1 (draft) and col1 (unconfigured type)
	// are not evaluated.
	if avaliados != 2 {
		t.Errorf("avaliados = %d, want 2 (only configured non-draft entities)", avaliados)
	}
	if incompletos != 1 {
		t.Errorf("incompletos = %d, want 1 (only m1)", incompletos)
	}

	// The listing reads from the CACHE: non-null catalog_completeness for the
	// non-draft ones, reflecting the written result.
	rec := do(t, h, http.MethodGet, "/api/v1/entities", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /entities status = %d (corpo=%s)", rec.Code, rec.Body.String())
	}
	list := decodeList(t, rec.Body.Bytes())
	porID := map[string]entityCardDTO{}
	for _, item := range list.Items {
		porID[item.ID] = item
	}

	m1 := porID["m1"]
	if m1.CatalogCompleteness == nil {
		t.Fatal("m1.catalog_completeness = nil, quero cache preenchido")
	}
	if m1.CatalogCompleteness.Complete {
		t.Error("m1.complete = true, quero false (sem sinopse)")
	}

	m2 := porID["m2"]
	if m2.CatalogCompleteness == nil || !m2.CatalogCompleteness.Complete {
		t.Errorf("m2.catalog_completeness = %+v, quero {true, []}", m2.CatalogCompleteness)
	}

	col1 := porID["col1"]
	if col1.CatalogCompleteness != nil {
		t.Errorf("col1.catalog_completeness = %+v, want nil (no cached row for an unconfigured type)", col1.CatalogCompleteness)
	}
	var col1Rows int
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", "col1").Scan(&col1Rows); err != nil {
		t.Fatalf("count(col1): %v", err)
	}
	if col1Rows != 0 {
		t.Errorf("entity_catalog_completeness[col1] count = %d, want 0 (unconfigured type must not be upserted)", col1Rows)
	}
}

// TestAvaliarERecalcularUmItemEntityAusenteDevolveErro covers the best-effort
// criterion of the loop: when an entity disappears between the listing and the
// processing (concurrent purge -- same scenario as
// autoMatchLote/EnriquecerRetroativo), evaluateCatalogCompleteness returns an
// error (it does not panic); it is this error that RecalcularCompletudeCatalogacao only
// logs and moves on to the next item, without aborting the batch.
func TestAvaliarERecalcularUmItemEntityAusenteDevolveErro(t *testing.T) {
	_, d := setupEntitiesServer(t)
	s := New("v-teste", d)
	ctx := context.Background()
	cfg := catalogCompletenessSettings{"movie": {Description: true}}
	langCfg, err := s.obterLanguageSettings(ctx)
	if err != nil {
		t.Fatalf("obterLanguageSettings: %v", err)
	}

	_, evaluated, err := s.evaluateCatalogCompleteness(ctx, cfg, langCfg, "fantasma")
	if err == nil {
		t.Fatal("expected error for a missing entity, got nil")
	}
	if evaluated {
		t.Error("evaluated = true for a missing entity, want false")
	}
}

// TestRecalcularCompletudeCatalogacaoNaoAbortaComItemIsoladoRuim proves, at
// the loop level, that ONE failing item (entity referenced but absent from
// the database -- it cannot happen via the real paged listing, but the loop handles the
// error of ONE item without interrupting the others) does not prevent the OTHER items of
// the same run from being evaluated and written: it seeds several valid items
// and confirms that ALL of them appear in the cache at the end.
func TestRecalcularCompletudeCatalogacaoAvaliaTodosOsItensValidos(t *testing.T) {
	h, d := setupEntitiesServer(t)
	corpo := catalogCompletenessSettings{"movie": {Description: true}}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", corpo); rec.Code != http.StatusOK {
		t.Fatalf("PUT settings status = %d", rec.Code)
	}
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		semearEntity(t, d, id, "movie", "Filme "+id)
	}

	s := New("v-teste", d)
	avaliados, _, err := s.RecalcularCompletudeCatalogacao(context.Background(), nil)
	if err != nil {
		t.Fatalf("RecalcularCompletudeCatalogacao: %v", err)
	}
	if avaliados != 5 {
		t.Fatalf("avaliados = %d, quero 5 (todos processados, nenhum abortou o lote)", avaliados)
	}
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		var n int
		if err := d.Read.QueryRowContext(context.Background(),
			"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", id).Scan(&n); err != nil {
			t.Fatalf("count(%s): %v", id, err)
		}
		if n != 1 {
			t.Errorf("entity_catalog_completeness[%s] count = %d, quero 1", id, n)
		}
	}
}

// TestEntityCatalogCompletenessApagadaEmCascataAoPurgarEntity covers the
// acceptance criterion: the cache row goes away together when the entity is purged
// (ON DELETE CASCADE of migration 0014) -- no orphan row.
func TestEntityCatalogCompletenessApagadaEmCascataAoPurgarEntity(t *testing.T) {
	h, d := setupEntitiesServer(t)
	semearEntity(t, d, "m1", "movie", "Filme")

	s := New("v-teste", d)
	if _, _, err := s.RecalcularCompletudeCatalogacao(context.Background(), nil); err != nil {
		t.Fatalf("RecalcularCompletudeCatalogacao: %v", err)
	}

	var antes int
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", "m1").Scan(&antes); err != nil {
		t.Fatalf("count antes: %v", err)
	}
	if antes != 1 {
		t.Fatalf("linha de completude não foi gravada antes da purga (count=%d)", antes)
	}

	rec := do(t, h, http.MethodDelete, "/api/v1/entities/m1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d (corpo=%s)", rec.Code, rec.Body.String())
	}

	var depois int
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", "m1").Scan(&depois); err != nil {
		t.Fatalf("count depois: %v", err)
	}
	if depois != 0 {
		t.Errorf("entity_catalog_completeness ainda tem linha para m1 após purga (count=%d), quero 0 (ON DELETE CASCADE)", depois)
	}
}

// TestRecalculateCatalogCompletenessSkipsUnconfiguredTypes proves the batch sweep
// evaluates and persists only the entity types present in the configured ruler:
// unconfigured types count neither as evaluated nor as incomplete, get no cache row,
// and the configured ones keep being evaluated normally.
func TestRecalculateCatalogCompletenessSkipsUnconfiguredTypes(t *testing.T) {
	h, d := setupEntitiesServer(t)
	body := catalogCompletenessSettings{"movie": {Description: true}}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", body); rec.Code != http.StatusOK {
		t.Fatalf("PUT settings status = %d (body=%s)", rec.Code, rec.Body.String())
	}

	semearEntity(t, d, "m1", "movie", "Movie without synopsis")
	semearEntity(t, d, "m2", "movie", "Movie with synopsis")
	if _, err := escrita(t, d).AtualizarEntity(context.Background(), sqlcgen.AtualizarEntityParams{
		ID: "m2", Type: "movie", Title: "Movie with synopsis", Status: "cataloged",
		Description: nsOf("A synopsis"),
	}); err != nil {
		t.Fatalf("AtualizarEntity m2: %v", err)
	}
	semearEntity(t, d, "ep1", "episode", "Episode without synopsis")
	semearEntity(t, d, "col1", "collection", "Collection without synopsis")

	evaluated, incomplete, err := New("v-teste", d).RecalcularCompletudeCatalogacao(context.Background(), nil)
	if err != nil {
		t.Fatalf("RecalcularCompletudeCatalogacao: %v", err)
	}
	if evaluated != 2 {
		t.Errorf("evaluated = %d, want 2 (only configured types)", evaluated)
	}
	if incomplete != 1 {
		t.Errorf("incomplete = %d, want 1 (only m1)", incomplete)
	}

	for _, id := range []string{"m1", "m2"} {
		var n int
		if err := d.Read.QueryRowContext(context.Background(),
			"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", id).Scan(&n); err != nil {
			t.Fatalf("count(%s): %v", id, err)
		}
		if n != 1 {
			t.Errorf("entity_catalog_completeness[%s] count = %d, want 1 (configured type)", id, n)
		}
	}
	for _, id := range []string{"ep1", "col1"} {
		var n int
		if err := d.Read.QueryRowContext(context.Background(),
			"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", id).Scan(&n); err != nil {
			t.Fatalf("count(%s): %v", id, err)
		}
		if n != 0 {
			t.Errorf("entity_catalog_completeness[%s] count = %d, want 0 (unconfigured type)", id, n)
		}
	}
}

// TestRecalculateCatalogCompletenessRemovesStaleRowsWhenTypeLeavesSettings proves a
// type removed from the ruler does not keep a stale cached result: its rows are
// deleted, so the listing reads null (no incomplete badge) instead of an old
// incomplete answer, while configured types keep their freshly evaluated rows.
func TestRecalculateCatalogCompletenessRemovesStaleRowsWhenTypeLeavesSettings(t *testing.T) {
	h, d := setupEntitiesServer(t)
	initial := catalogCompletenessSettings{
		"movie":      {Description: true},
		"collection": {Description: true},
	}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", initial); rec.Code != http.StatusOK {
		t.Fatalf("PUT initial settings status = %d (body=%s)", rec.Code, rec.Body.String())
	}
	semearEntity(t, d, "m1", "movie", "Movie without synopsis")
	semearEntity(t, d, "col1", "collection", "Collection without synopsis")

	if _, _, err := New("v-teste", d).RecalcularCompletudeCatalogacao(context.Background(), nil); err != nil {
		t.Fatalf("first RecalcularCompletudeCatalogacao: %v", err)
	}
	var staleBefore int
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", "col1").Scan(&staleBefore); err != nil {
		t.Fatalf("count(col1) before: %v", err)
	}
	if staleBefore != 1 {
		t.Fatalf("entity_catalog_completeness[col1] count = %d, want 1 before removing the type", staleBefore)
	}

	reduced := catalogCompletenessSettings{"movie": {Description: true}}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", reduced); rec.Code != http.StatusOK {
		t.Fatalf("PUT reduced settings status = %d (body=%s)", rec.Code, rec.Body.String())
	}
	evaluated, incomplete, err := New("v-teste", d).RecalcularCompletudeCatalogacao(context.Background(), nil)
	if err != nil {
		t.Fatalf("second RecalcularCompletudeCatalogacao: %v", err)
	}
	if evaluated != 1 || incomplete != 1 {
		t.Errorf("evaluated, incomplete = %d, %d; want 1, 1 (only movie)", evaluated, incomplete)
	}

	var staleAfter int
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", "col1").Scan(&staleAfter); err != nil {
		t.Fatalf("count(col1) after: %v", err)
	}
	if staleAfter != 0 {
		t.Errorf("entity_catalog_completeness[col1] count = %d, want 0 after removing the type", staleAfter)
	}
	var movieRows int
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", "m1").Scan(&movieRows); err != nil {
		t.Fatalf("count(m1) after: %v", err)
	}
	if movieRows != 1 {
		t.Errorf("entity_catalog_completeness[m1] count = %d, want 1 (configured type keeps its row)", movieRows)
	}

	rec := do(t, h, http.MethodGet, "/api/v1/entities", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /entities status = %d (body=%s)", rec.Code, rec.Body.String())
	}
	for _, item := range decodeList(t, rec.Body.Bytes()).Items {
		if item.ID == "col1" && item.CatalogCompleteness != nil {
			t.Errorf("col1.catalog_completeness = %+v, want nil after stale cleanup", item.CatalogCompleteness)
		}
	}
}

// TestRecalculateCatalogCompletenessWithEmptySettingsClearsCache covers the empty
// ruler: every cached row is stale and must be removed, with nothing evaluated.
func TestRecalculateCatalogCompletenessWithEmptySettingsClearsCache(t *testing.T) {
	h, d := setupEntitiesServer(t)
	semearEntity(t, d, "m1", "movie", "Movie")

	if _, _, err := New("v-teste", d).RecalcularCompletudeCatalogacao(context.Background(), nil); err != nil {
		t.Fatalf("first RecalcularCompletudeCatalogacao: %v", err)
	}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", catalogCompletenessSettings{}); rec.Code != http.StatusOK {
		t.Fatalf("PUT empty settings status = %d (body=%s)", rec.Code, rec.Body.String())
	}
	evaluated, incomplete, err := New("v-teste", d).RecalcularCompletudeCatalogacao(context.Background(), nil)
	if err != nil {
		t.Fatalf("second RecalcularCompletudeCatalogacao: %v", err)
	}
	if evaluated != 0 || incomplete != 0 {
		t.Errorf("evaluated, incomplete = %d, %d; want 0, 0", evaluated, incomplete)
	}
	var rows int
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM entity_catalog_completeness").Scan(&rows); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if rows != 0 {
		t.Errorf("entity_catalog_completeness rows = %d, want 0 with an empty ruler", rows)
	}
}

// semearEntityComSinopse creates a non-draft entity with a filled description.
func semearEntityComSinopse(t *testing.T, d *db.DB, id, entityType, title, synopsis string) {
	t.Helper()
	if _, err := escrita(t, d).CriarEntity(context.Background(), sqlcgen.CriarEntityParams{
		ID:          id,
		Type:        entityType,
		Title:       title,
		Description: nsOf(synopsis),
	}); err != nil {
		t.Fatalf("CriarEntity(%s): %v", id, err)
	}
}

// TestEvaluateCatalogCompletenessSkipsDraftEntity proves the reload re-check: an
// entity that is a draft when reloaded is not evaluated and gets no cache row.
func TestEvaluateCatalogCompletenessSkipsDraftEntity(t *testing.T) {
	_, d := setupEntitiesServer(t)
	s := New("v-teste", d)
	ctx := context.Background()
	cfg := catalogCompletenessSettings{"movie": {Description: true}}
	langCfg, err := s.obterLanguageSettings(ctx)
	if err != nil {
		t.Fatalf("obterLanguageSettings: %v", err)
	}

	semearEntity(t, d, "d1", "movie", "Draft")
	definirStatus(t, d, "d1", "draft")

	_, evaluated, err := s.evaluateCatalogCompleteness(ctx, cfg, langCfg, "d1")
	if err != nil {
		t.Fatalf("evaluateCatalogCompleteness: %v", err)
	}
	if evaluated {
		t.Error("evaluated = true for a draft entity, want false")
	}
	var rows int
	if err := d.Read.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", "d1").Scan(&rows); err != nil {
		t.Fatalf("count(d1): %v", err)
	}
	if rows != 0 {
		t.Errorf("entity_catalog_completeness[d1] count = %d, want 0", rows)
	}
}

// inserirLinhaCompletudeOrfa inserts a cache row for a nonexistent entity, bypassing
// the FK just for the test setup, so the stale-row cleanup can be checked for orphans.
func inserirLinhaCompletudeOrfa(t *testing.T, d *db.DB, entityID string) {
	t.Helper()
	ctx := context.Background()
	conn, err := d.Write.Conn(ctx)
	if err != nil {
		t.Fatalf("Write.Conn: %v", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatalf("disable foreign_keys: %v", err)
	}
	defer func() {
		if _, err := conn.ExecContext(context.Background(), "PRAGMA foreign_keys = ON"); err != nil {
			t.Errorf("re-enable foreign_keys: %v", err)
		}
	}()
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO entity_catalog_completeness (entity_id, complete, missing_json) VALUES (?, 0, '[]')`,
		entityID); err != nil {
		t.Fatalf("insert orphan completeness row: %v", err)
	}
}

// TestRecalculateCatalogCompletenessCleansDraftAndOrphanRows proves stale-row cleanup
// covers entities that became draft and orphan cache rows, not only types that left
// the ruler.
func TestRecalculateCatalogCompletenessCleansDraftAndOrphanRows(t *testing.T) {
	h, d := setupEntitiesServer(t)
	body := catalogCompletenessSettings{"movie": {Description: true}}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", body); rec.Code != http.StatusOK {
		t.Fatalf("PUT settings status = %d (body=%s)", rec.Code, rec.Body.String())
	}
	semearEntityComSinopse(t, d, "m1", "movie", "Movie", "Synopsis")
	semearEntity(t, d, "d1", "movie", "Will become draft")

	if evaluated, _, err := New("v-teste", d).RecalcularCompletudeCatalogacao(context.Background(), nil); err != nil || evaluated != 2 {
		t.Fatalf("first sweep: evaluated=%d err=%v, want 2, nil", evaluated, err)
	}

	definirStatus(t, d, "d1", "draft")
	inserirLinhaCompletudeOrfa(t, d, "orphan-ghost")

	evaluated, incomplete, err := New("v-teste", d).RecalcularCompletudeCatalogacao(context.Background(), nil)
	if err != nil {
		t.Fatalf("second sweep: %v", err)
	}
	if evaluated != 1 || incomplete != 0 {
		t.Errorf("evaluated, incomplete = %d, %d; want 1, 0", evaluated, incomplete)
	}
	for _, id := range []string{"d1", "orphan-ghost"} {
		var rows int
		if err := d.Read.QueryRowContext(context.Background(),
			"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", id).Scan(&rows); err != nil {
			t.Fatalf("count(%s): %v", id, err)
		}
		if rows != 0 {
			t.Errorf("entity_catalog_completeness[%s] count = %d, want 0 after stale cleanup", id, rows)
		}
	}
	var movieRows int
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", "m1").Scan(&movieRows); err != nil {
		t.Fatalf("count(m1): %v", err)
	}
	if movieRows != 1 {
		t.Errorf("entity_catalog_completeness[m1] count = %d, want 1", movieRows)
	}
}

// TestRecalculateCatalogCompletenessMultiPage sweeps more than one page (>200
// entities), proving LIMIT/OFFSET paging persists every row and the counters cover
// both pages.
func TestRecalculateCatalogCompletenessMultiPage(t *testing.T) {
	h, d := setupEntitiesServer(t)
	body := catalogCompletenessSettings{"movie": {Description: true}}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", body); rec.Code != http.StatusOK {
		t.Fatalf("PUT settings status = %d (body=%s)", rec.Code, rec.Body.String())
	}

	const totalEntities = 205
	for i := 0; i < totalEntities; i++ {
		params := sqlcgen.CriarEntityParams{
			ID:    fmt.Sprintf("mp-%03d", i),
			Type:  "movie",
			Title: fmt.Sprintf("Movie %d", i),
		}
		if i%2 == 0 {
			params.Description = nsOf("A synopsis")
		}
		if _, err := escrita(t, d).CriarEntity(context.Background(), params); err != nil {
			t.Fatalf("CriarEntity(mp-%03d): %v", i, err)
		}
	}

	reg := &registroGravado{}
	evaluated, incomplete, err := New("v-teste", d).RecalcularCompletudeCatalogacao(context.Background(), reg)
	if err != nil {
		t.Fatalf("RecalcularCompletudeCatalogacao: %v", err)
	}
	if evaluated != totalEntities {
		t.Errorf("evaluated = %d, want %d (both pages)", evaluated, totalEntities)
	}
	if incomplete != 102 {
		t.Errorf("incomplete = %d, want 102 (odd indices without synopsis)", incomplete)
	}
	var rows int
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM entity_catalog_completeness").Scan(&rows); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if rows != totalEntities {
		t.Errorf("entity_catalog_completeness rows = %d, want %d", rows, totalEntities)
	}
	if len(reg.progressos) != totalEntities {
		t.Fatalf("progressos = %d, want %d", len(reg.progressos), totalEntities)
	}
	if reg.progressos[len(reg.progressos)-1].Atual != totalEntities || reg.progressos[len(reg.progressos)-1].Total != totalEntities {
		t.Errorf("last progress = %+v, want Atual=Total=%d", reg.progressos[len(reg.progressos)-1], totalEntities)
	}
}

// TestRecalculateCatalogCompletenessTwoConfiguredTypes proves each configured type is
// swept with its own ruler and persisted, while an unconfigured type is ignored.
func TestRecalculateCatalogCompletenessTwoConfiguredTypes(t *testing.T) {
	h, d := setupEntitiesServer(t)
	body := catalogCompletenessSettings{
		"movie": {Description: true, Artwork: []string{"poster"}},
		"tv":    {Description: true},
	}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", body); rec.Code != http.StatusOK {
		t.Fatalf("PUT settings status = %d (body=%s)", rec.Code, rec.Body.String())
	}

	semearEntityComSinopse(t, d, "m1", "movie", "Movie missing poster", "Synopsis")
	semearEntityComSinopse(t, d, "m2", "movie", "Movie with poster", "Synopsis")
	semearAssetVivo(t, d, "poster-m2", "m2", "poster", "poster.png")
	semearEntityComSinopse(t, d, "t1", "tv", "TV complete", "Synopsis")
	semearEntity(t, d, "t2", "tv", "TV missing synopsis")
	semearEntity(t, d, "ep1", "episode", "Unconfigured episode")

	evaluated, incomplete, err := New("v-teste", d).RecalcularCompletudeCatalogacao(context.Background(), nil)
	if err != nil {
		t.Fatalf("RecalcularCompletudeCatalogacao: %v", err)
	}
	if evaluated != 4 || incomplete != 2 {
		t.Errorf("evaluated, incomplete = %d, %d; want 4, 2", evaluated, incomplete)
	}
	for _, id := range []string{"m1", "m2", "t1", "t2"} {
		var rows int
		if err := d.Read.QueryRowContext(context.Background(),
			"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", id).Scan(&rows); err != nil {
			t.Fatalf("count(%s): %v", id, err)
		}
		if rows != 1 {
			t.Errorf("entity_catalog_completeness[%s] count = %d, want 1", id, rows)
		}
	}
	var epRows int
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", "ep1").Scan(&epRows); err != nil {
		t.Fatalf("count(ep1): %v", err)
	}
	if epRows != 0 {
		t.Errorf("entity_catalog_completeness[ep1] count = %d, want 0", epRows)
	}
	wantMissing := map[string]string{
		"m1": `["artwork:poster"]`,
		"t2": `["description"]`,
	}
	for id, want := range wantMissing {
		var got string
		if err := d.Read.QueryRowContext(context.Background(),
			"SELECT missing_json FROM entity_catalog_completeness WHERE entity_id = ?", id).Scan(&got); err != nil {
			t.Fatalf("missing_json(%s): %v", id, err)
		}
		if got != want {
			t.Errorf("missing_json[%s] = %s, want %s", id, got, want)
		}
	}
}

// TestRecalculateCatalogCompletenessContinuesWhenOneItemWriteFails forces ONE row of a
// page to fail inside the batch transaction (a conflicting trigger) and proves the
// fallback persists the other rows and completes the sweep with sane counters.
func TestRecalculateCatalogCompletenessContinuesWhenOneItemWriteFails(t *testing.T) {
	h, d := setupEntitiesServer(t)
	body := catalogCompletenessSettings{"movie": {Description: true}}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", body); rec.Code != http.StatusOK {
		t.Fatalf("PUT settings status = %d (body=%s)", rec.Code, rec.Body.String())
	}
	ctx := context.Background()
	semearEntityComSinopse(t, d, "a-good", "movie", "Good complete", "Synopsis")
	semearEntity(t, d, "m-bad", "movie", "Bad conflicting")
	semearEntity(t, d, "z-good", "movie", "Good incomplete")

	if _, err := d.Write.ExecContext(ctx, `CREATE TRIGGER fail_bad_completeness
		BEFORE INSERT ON entity_catalog_completeness
		WHEN NEW.entity_id = 'm-bad'
		BEGIN SELECT RAISE(ABORT, 'forced failure'); END;`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	evaluated, incomplete, err := New("v-teste", d).RecalcularCompletudeCatalogacao(ctx, nil)
	if err != nil {
		t.Fatalf("RecalcularCompletudeCatalogacao aborted on one bad item: %v", err)
	}
	if evaluated != 2 || incomplete != 1 {
		t.Errorf("evaluated, incomplete = %d, %d; want 2, 1 (only persisted rows)", evaluated, incomplete)
	}
	for _, id := range []string{"a-good", "z-good"} {
		var rows int
		if err := d.Read.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", id).Scan(&rows); err != nil {
			t.Fatalf("count(%s): %v", id, err)
		}
		if rows != 1 {
			t.Errorf("entity_catalog_completeness[%s] count = %d, want 1 after batch fallback", id, rows)
		}
	}
	var badRows int
	if err := d.Read.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", "m-bad").Scan(&badRows); err != nil {
		t.Fatalf("count(m-bad): %v", err)
	}
	if badRows != 0 {
		t.Errorf("entity_catalog_completeness[m-bad] count = %d, want 0 (failed item skipped)", badRows)
	}
}

// TestWriteCompletenessBatchFallsBackOnForeignKeyFailure covers the original purged
// entity scenario: an entity_id that no longer exists fails with a FK error inside the
// page transaction, and the other rows still persist one by one.
func TestWriteCompletenessBatchFallsBackOnForeignKeyFailure(t *testing.T) {
	_, d := setupEntitiesServer(t)
	s := New("v-teste", d)
	ctx := context.Background()
	semearEntity(t, d, "a", "movie", "A")
	semearEntity(t, d, "z", "movie", "Z")

	batch := []completenessUpsert{
		{params: sqlcgen.UpsertEntityCatalogCompletenessParams{EntityID: "a", Complete: 1, MissingJson: `[]`}, complete: true},
		{params: sqlcgen.UpsertEntityCatalogCompletenessParams{EntityID: "ghost", Complete: 0, MissingJson: `["description"]`}, complete: false},
		{params: sqlcgen.UpsertEntityCatalogCompletenessParams{EntityID: "z", Complete: 0, MissingJson: `["description"]`}, complete: false},
	}
	written, incomplete, err := s.writeCompletenessBatch(ctx, batch)
	if err != nil {
		t.Fatalf("writeCompletenessBatch: %v", err)
	}
	if written != 2 || incomplete != 1 {
		t.Errorf("written, incomplete = %d, %d; want 2, 1", written, incomplete)
	}
	for _, id := range []string{"a", "z"} {
		var rows int
		if err := d.Read.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM entity_catalog_completeness WHERE entity_id = ?", id).Scan(&rows); err != nil {
			t.Fatalf("count(%s): %v", id, err)
		}
		if rows != 1 {
			t.Errorf("entity_catalog_completeness[%s] count = %d, want 1", id, rows)
		}
	}
}

// TestEvaluateCatalogCompletenessParityWithResolver compares the batch evaluation with
// the live detail path on a representative entity exercising external fields, override,
// cast, keywords, artwork and tree ownership.
func TestEvaluateCatalogCompletenessParityWithResolver(t *testing.T) {
	_, d := setupEntitiesServer(t)
	ctx := context.Background()
	prov := &detProvider{
		raw: json.RawMessage(`{}`),
		campos: map[string]any{
			"keywords": map[string]any{
				"pt-BR": []any{"ficcao", "acao"},
				"en":    []any{"sci-fi"},
			},
			"runtime":                 136,
			"certification_by_region": map[string]any{"BR": "14"},
			"cast": []any{
				map[string]any{"source_id": "6384", "name": "Keanu Reeves", "character": "Neo", "order": 0},
			},
		},
	}
	cfg := catalogCompletenessSettings{
		"tv": {
			Description:   true,
			Runtime:       true,
			Certification: true,
			Keywords:      true,
			Cast:          true,
			MediaFile:     true,
			Artwork:       []string{"poster", "fanart"},
		},
	}
	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal cfg: %v", err)
	}
	if _, err := escrita(t, d).UpsertAppSetting(ctx, sqlcgen.UpsertAppSettingParams{
		Key:       appSettingCatalogCompleteness,
		ValueJson: nsOf(string(cfgJSON)),
	}); err != nil {
		t.Fatalf("UpsertAppSetting: %v", err)
	}

	semearEntity(t, d, "series", "tv", "Serie")
	semearEntity(t, d, "season-1", "season", "Temporada 1")
	semearEntity(t, d, "episode-1", "episode", "Episodio 1")
	ligarFilhoOrdenado(t, d, "rel-season", "series", "season-1", "tv_season", 1)
	ligarFilhoOrdenado(t, d, "rel-episode", "season-1", "episode-1", "tv_episode", 1)
	semearFile(t, d, "file-1", "episode-1", "/lib/series/s01e01.mkv", "present", 1, "")
	semearAssetVivo(t, d, "asset-poster", "series", "poster", "poster.png")
	semearMediaExternal(t, d, "ext-1", "series", "tmdb", `{"fixture":true}`)
	if _, err := escrita(t, d).UpsertMediaOverride(ctx, sqlcgen.UpsertMediaOverrideParams{
		EntityID:     "series",
		OverrideJson: nsOf(`{"description":"Sinopse do dono"}`),
	}); err != nil {
		t.Fatalf("UpsertMediaOverride: %v", err)
	}

	s := New("v-teste", d, WithSearchProvider(prov))
	langCfg, err := s.obterLanguageSettings(ctx)
	if err != nil {
		t.Fatalf("obterLanguageSettings: %v", err)
	}
	batchResult, evaluated, err := s.evaluateCatalogCompleteness(ctx, cfg, langCfg, "series")
	if err != nil {
		t.Fatalf("evaluateCatalogCompleteness: %v", err)
	}
	if !evaluated {
		t.Fatal("evaluated = false for a non-draft entity")
	}

	live, found, err := s.resolverEntity(ctx, "series", "", false)
	if err != nil {
		t.Fatalf("resolverEntity: %v", err)
	}
	if !found {
		t.Fatal("resolverEntity found = false")
	}
	if live.CatalogCompleteness == nil {
		t.Fatal("resolverEntity catalog_completeness = nil")
	}
	if batchResult.Complete != live.CatalogCompleteness.Complete ||
		!slices.Equal(batchResult.Missing, live.CatalogCompleteness.Missing) {
		t.Fatalf("batch %+v diverges from live %+v", batchResult, *live.CatalogCompleteness)
	}
	want := resultadoCompletude{Complete: false, Missing: []string{"artwork:fanart"}}
	if batchResult.Complete != want.Complete || !slices.Equal(batchResult.Missing, want.Missing) {
		t.Errorf("batch result = %+v, want %+v", batchResult, want)
	}
}
