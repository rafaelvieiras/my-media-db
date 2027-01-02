package imvdb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/provider"
)

func TestClientSearchDetailAndArtwork(t *testing.T) {
	const key = "test-app-key"
	authSeen := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("IMVDB-APP-KEY") != key {
			http.Error(w, "missing key", http.StatusForbidden)
			return
		}
		if r.Header.Get("User-Agent") != userAgent {
			http.Error(w, "missing user agent", http.StatusForbidden)
			return
		}
		authSeen = true
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/search/videos":
			_, _ = w.Write([]byte(`{"results":[{"id":123456789012,"song_title":"Mamma Mia","year":1975,"url":"https://imvdb.com/video/abba/mamma-mia","image":{"o":"https://s3.amazonaws.com/images.imvdb.com/video/a.jpg","l":"https://s3.amazonaws.com/images.imvdb.com/video/b.jpg"},"artists":[{"name":"ABBA"}]}]}`))
		case "/api/v1/video/123456789012":
			_, _ = w.Write([]byte(`{"id":123456789012,"song_title":"Mamma Mia","year":1975,"url":"https://imvdb.com/video/abba/mamma-mia","image":{"o":"https://s3.amazonaws.com/images.imvdb.com/video/a.jpg"},"artists":[{"name":"ABBA"}],"directors":[{"position_name":"Director","position_code":"dir","entity_name":"Lasse Hallström"}],"credits":{"total_credits":2,"crew":[{"position_name":"Director","position_code":"dir","entity_name":"Lasse Hallström"},{"position_name":"Producer","position_code":"prod","entity_name":"Benny Andersson"}],"cast":[]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := New(Credencial{APIKey: key}, srv.Client(), srv.URL+"/api/v1")
	results, err := client.Buscar(context.Background(), "Mamma Mia", "music_video", "")
	if err != nil {
		t.Fatalf("Buscar: %v", err)
	}
	if len(results) != 1 || results[0].Source != "imvdb" || results[0].SourceID != "123456789012" || results[0].Type != "music_video" || results[0].Title != "Mamma Mia" {
		t.Fatalf("results = %+v", results)
	}
	if results[0].PosterURL == nil || *results[0].PosterURL == "" {
		t.Errorf("poster missing: %+v", results[0])
	}

	if results, err := client.Buscar(context.Background(), "x", "movie", ""); err != nil || len(results) != 0 {
		t.Errorf("Buscar movie = %+v, %v; want empty", results, err)
	}
	if !authSeen {
		t.Fatal("auth header was not observed")
	}

	raw, err := client.BuscarDetalhe(context.Background(), "123456789012", "music_video", nil)
	if err != nil {
		t.Fatalf("BuscarDetalhe: %v", err)
	}
	canonical, err := client.MapearDetalhe(raw)
	if err != nil {
		t.Fatalf("MapearDetalhe: %v", err)
	}
	if canonical["title"] != "Mamma Mia" || canonical["release_date"] != "1975-01-01" {
		t.Errorf("canonical = %+v", canonical)
	}
	ext, _ := canonical["extension_data"].(map[string]any)
	ns, _ := ext["plugin.imvdb@1"].(map[string]any)
	if ns["artist"] != "ABBA" || ns["director"] != "Lasse Hallström" {
		t.Errorf("extension_data = %+v", canonical["extension_data"])
	}

	arts, err := client.BuscarArtes(context.Background(), provider.ExternalIDs{Imvdb: "123456789012"}, "music_video", nil)
	if err != nil {
		t.Fatalf("BuscarArtes: %v", err)
	}
	if len(arts) != 1 || arts[0].Kind != "poster" || arts[0].URL == "" {
		t.Errorf("arts = %+v", arts)
	}
	if !client.ArtworkIDsUsable(context.Background(), provider.ExternalIDs{Imvdb: "1"}, "music_video") {
		t.Error("ArtworkIDsUsable should be true for imvdb id")
	}
	if client.ArtworkIDsUsable(context.Background(), provider.ExternalIDs{Imvdb: "1"}, "movie") {
		t.Error("ArtworkIDsUsable should be false for movie")
	}
}

func TestClientUnconfiguredDegrades(t *testing.T) {
	client := New(Credencial{}, nil, "http://127.0.0.1:1")
	results, err := client.Buscar(context.Background(), "x", "music_video", "")
	if err != nil || len(results) != 0 {
		t.Fatalf("Buscar unconfigured = %+v, %v", results, err)
	}
	if _, err := client.BuscarDetalhe(context.Background(), "1", "music_video", nil); err == nil {
		t.Fatal("BuscarDetalhe unconfigured should fail")
	}
	if client.ArtesDisponiveis() || client.ArtworkAvailableForType("music_video") {
		t.Error("unconfigured client must not be available")
	}
}

func TestMapearDetalheAcceptsLegacyCreditsArray(t *testing.T) {
	raw := []byte(`{"id":123456789012,"song_title":"Mamma Mia","year":1975,"artists":[{"name":"ABBA"}],"credits":[{"entity_name":"Lasse Hallström","role":"Director"}]}`)
	canonical, err := New(Credencial{}, nil, "http://127.0.0.1:1").MapearDetalhe(raw)
	if err != nil {
		t.Fatalf("MapearDetalhe: %v", err)
	}
	ext, _ := canonical["extension_data"].(map[string]any)
	ns, _ := ext["plugin.imvdb@1"].(map[string]any)
	if ns["director"] != "Lasse Hallström" {
		t.Errorf("director = %v, want Lasse Hallström", ns["director"])
	}
}
