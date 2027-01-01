package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/provider/imvdb"
)

func imvdbFixtureServer(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/") && r.Header.Get("IMVDB-APP-KEY") != "test-key" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		paths = append(paths, r.URL.Path)
		switch {
		case r.URL.Path == "/api/v1/search/videos":
			_, _ = w.Write([]byte(`{"results":[{"id":123456789012,"song_title":"Mamma Mia","year":1975,"url":"https://imvdb.com/video/abba/mamma-mia","image":{"o":"` + "http://" + r.Host + `/img.jpg"},"artists":[{"name":"ABBA"}]}]}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/video/"):
			_, _ = w.Write([]byte(`{"id":123456789012,"song_title":"Mamma Mia","year":1975,"url":"https://imvdb.com/video/abba/mamma-mia","image":{"o":"` + "http://" + r.Host + `/img.jpg"},"artists":[{"name":"ABBA"}]}`))
		case r.URL.Path == "/img.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(pngFake)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &paths
}

func imvdbTestClient(t *testing.T, srv *httptest.Server) *imvdb.Client {
	t.Helper()
	return imvdb.New(imvdb.Credencial{APIKey: "test-key"}, srv.Client(), srv.URL+"/api/v1")
}

func TestImportMusicVideoFromIMVDBIsIdempotent(t *testing.T) {
	srv, _ := imvdbFixtureServer(t)
	client := imvdbTestClient(t, srv)
	h, d := setupSearchServer(t, WithSearchProvider(client), WithAssetsDir(t.TempDir()))

	body := map[string]string{"source": "imvdb", "source_id": "123456789012", "type": "music_video"}
	rec := do(t, h, http.MethodPost, "/api/v1/import", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first import status = %d, want 201 (body=%s)", rec.Code, rec.Body.String())
	}
	var first struct {
		ID            string                    `json:"id"`
		Type          string                    `json:"type"`
		ExternalIDs   map[string]string         `json:"external_ids"`
		ExtensionData map[string]map[string]any `json:"extension_data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode first import: %v (body=%s)", err, rec.Body.String())
	}
	if first.Type != "music_video" || first.ExternalIDs["imvdb"] != "123456789012" {
		t.Errorf("first import = %+v", first)
	}
	ns := first.ExtensionData["plugin.imvdb@1"]
	if ns == nil || ns["artist"] != "ABBA" {
		t.Errorf("extension_data = %+v", first.ExtensionData)
	}

	rec = do(t, h, http.MethodPost, "/api/v1/import", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("second import status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var second struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatalf("decode second import: %v", err)
	}
	if second.ID != first.ID {
		t.Errorf("second import id = %q, want same %q", second.ID, first.ID)
	}
	if n := contarServer(t, d, `SELECT COUNT(*) FROM entity WHERE type = 'music_video'`); n != 1 {
		t.Errorf("music_video entities = %d, want 1", n)
	}
}

func TestAutoMatchMusicVideoAppliesIMVDBIdentityAndArtworkAsset(t *testing.T) {
	srv, paths := imvdbFixtureServer(t)
	client := imvdbTestClient(t, srv)
	assets := t.TempDir()
	database, err := db.Open(db.Config{Path: filepath.Join(t.TempDir(), "musicvideo.sqlite")})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s := New("v-teste", database, WithSearchProvider(client), WithAssetsDir(assets))
	s.pluginEntityTypes = map[string]bool{"music_video": true}

	q := sqlcgen.New(database.Write)
	if _, err := q.CriarEntity(context.Background(), sqlcgen.CriarEntityParams{
		ID:                "e-clip",
		Type:              "music_video",
		Title:             "Mamma Mia",
		ReleaseDate:       sql.NullString{String: "1975-01-01", Valid: true},
		ExtensionDataJson: sql.NullString{String: `{"plugin.imvdb@1":{"artist":"ABBA","group_key":"ABBA - Mamma Mia (1975)"}}`, Valid: true},
	}); err != nil {
		t.Fatalf("CriarEntity: %v", err)
	}
	if _, err := q.CriarMediaFile(context.Background(), sqlcgen.CriarMediaFileParams{
		ID:              "f-clip",
		EntityID:        "e-clip",
		Path:            "/lib/ABBA - Mamma Mia (1975)/ABBA - Mamma Mia (1975) - 1080p.mkv",
		MatchConfidence: sql.NullFloat64{Float64: 40, Valid: true},
		State:           "present",
	}); err != nil {
		t.Fatalf("CriarMediaFile: %v", err)
	}

	matched, err := s.TentarAutoMatchTipo(context.Background(), "e-clip")
	if err != nil {
		t.Fatalf("TentarAutoMatchTipo: %v", err)
	}
	if !matched {
		t.Fatalf("matched = false; searched paths = %v", *paths)
	}
	ent, err := q.ObterEntity(context.Background(), "e-clip")
	if err != nil {
		t.Fatalf("ObterEntity: %v", err)
	}
	if ent.Status != "cataloged" {
		t.Errorf("status = %q, want cataloged", ent.Status)
	}
	if !strings.Contains(ent.ExternalIdsJson.String, `"imvdb":"123456789012"`) {
		t.Errorf("external_ids_json = %s", ent.ExternalIdsJson.String)
	}
	if n := contarServer(t, database, `SELECT COUNT(*) FROM media_external WHERE entity_id = 'e-clip' AND source = 'imvdb'`); n != 1 {
		t.Errorf("media_external imvdb rows = %d, want 1", n)
	}
	if n := contarServer(t, database, `SELECT COUNT(*) FROM asset WHERE entity_id = 'e-clip' AND kind = 'poster' AND origin = 'external'`); n != 1 {
		t.Errorf("poster asset rows = %d, want 1", n)
	}
	if n := contarServer(t, database, `SELECT COUNT(*) FROM media_file WHERE entity_id = 'e-clip' AND match_confidence = 100`); n != 1 {
		t.Errorf("media_file confidence rows = %d, want 1", n)
	}
}

func contarServer(t *testing.T, d *db.DB, query string) int {
	t.Helper()
	var n int
	if err := d.Read.QueryRowContext(context.Background(), query).Scan(&n); err != nil {
		t.Fatalf("count (%s): %v", query, err)
	}
	return n
}

func TestAutoMatchMusicVideoUsesEmbeddedIMVDBIDWithoutSearch(t *testing.T) {
	srv, paths := imvdbFixtureServer(t)
	client := imvdbTestClient(t, srv)
	database, err := db.Open(db.Config{Path: filepath.Join(t.TempDir(), "musicvideo-id.sqlite")})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s := New("v-teste", database, WithSearchProvider(client), WithAssetsDir(t.TempDir()))
	s.pluginEntityTypes = map[string]bool{"music_video": true}

	q := sqlcgen.New(database.Write)
	if _, err := q.CriarEntity(context.Background(), sqlcgen.CriarEntityParams{
		ID:              "e-embedded",
		Type:            "music_video",
		Title:           "Mamma Mia",
		ExternalIdsJson: sql.NullString{String: `{"imvdb":"123456789012"}`, Valid: true},
	}); err != nil {
		t.Fatalf("CriarEntity: %v", err)
	}
	if _, err := q.CriarMediaFile(context.Background(), sqlcgen.CriarMediaFileParams{
		ID: "f-embedded", EntityID: "e-embedded", Path: "/lib/ABBA - Mamma Mia (1975) [imvdb-123456789012].mkv", State: "present",
	}); err != nil {
		t.Fatalf("CriarMediaFile: %v", err)
	}
	matched, err := s.TentarAutoMatchTipo(context.Background(), "e-embedded")
	if err != nil || !matched {
		t.Fatalf("TentarAutoMatchTipo = %v, %v; want true", matched, err)
	}
	for _, path := range *paths {
		if strings.Contains(path, "/search/") {
			t.Errorf("embedded id must not use search, saw %q", path)
		}
	}
	ent, err := q.ObterEntity(context.Background(), "e-embedded")
	if err != nil {
		t.Fatalf("ObterEntity: %v", err)
	}
	if ent.Status != "cataloged" {
		t.Errorf("status = %q, want cataloged", ent.Status)
	}
}

func TestIMVDBIdentityCollisionDetection(t *testing.T) {
	database, err := db.Open(db.Config{Path: filepath.Join(t.TempDir(), "collision.sqlite")})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s := New("v-teste", database)
	q := sqlcgen.New(database.Write)
	for _, id := range []string{"e-1", "e-2"} {
		if _, err := q.CriarEntity(context.Background(), sqlcgen.CriarEntityParams{
			ID: id, Type: "music_video", Title: "Mamma Mia",
			ExternalIdsJson: sql.NullString{String: `{"imvdb":"111111111111"}`, Valid: true},
		}); err != nil {
			t.Fatalf("CriarEntity %s: %v", id, err)
		}
	}
	foundID, _, found, err := s.acharColisaoExterna(context.Background(), "e-2", "music_video", "imvdb", "111111111111")
	if err != nil || !found || foundID != "e-1" {
		t.Fatalf("acharColisaoExterna = %q, %v, %v; want e-1, true, nil", foundID, found, err)
	}
}
