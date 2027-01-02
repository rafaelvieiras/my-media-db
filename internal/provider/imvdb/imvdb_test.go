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
			_, _ = w.Write([]byte(`{"id":123456789012,"song_title":"Mamma Mia","year":1975,"url":"https://imvdb.com/video/abba/mamma-mia","production_status":"released","version_number":1,"multiple_versions":false,"verified_credits":true,"is_imvdb_pick":true,"image":{"o":"https://s3.amazonaws.com/images.imvdb.com/video/a.jpg"},"artists":[{"name":"ABBA"}],"sources":[{"source":"youtube","source_slug":"youtube","source_data":"unfzfe8f9NI","is_primary":true}],"directors":[{"position_name":"Director","position_code":"dir","entity_id":60548,"entity_name":"Lasse Hallström","entity_slug":"lasse-hallstrom"}],"credits":{"total_credits":7,"crew":[{"position_name":"Director","position_code":"dir","entity_id":60548,"entity_name":"Lasse Hallström","entity_slug":"lasse-hallstrom"},{"position_name":"Producer","position_code":"prod","entity_id":376082,"entity_name":"Lasse Hallström","entity_slug":"lasse-hallstrom"},{"position_name":"Record Label","position_code":"label","entity_id":376083,"entity_name":"Polar Music International AB"}],"cast":[{"entity_id":262,"entity_name":"Agnetha F&auml;ltskog","entity_slug":"agnetha-fltskog","cast_roles":["Herself"]}]}}`))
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
	if len(results[0].Artists) != 1 || results[0].Artists[0] != "ABBA" {
		t.Errorf("artists = %+v, want [ABBA]", results[0].Artists)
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
	if ns["label"] != "Polar Music International AB" {
		t.Errorf("label = %v, want Polar Music International AB", ns["label"])
	}
	if ns["production_status"] != "released" || ns["verified_credits"] != true {
		t.Errorf("extension_data metadata = %+v", ns)
	}
	cast, _ := canonical["cast"].([]any)
	if len(cast) != 1 {
		t.Fatalf("cast = %+v, want 1", canonical["cast"])
	}
	castItem, _ := cast[0].(map[string]any)
	if castItem["name"] != "Agnetha Fältskog" || castItem["character"] != "Herself" || castItem["source_id"] != "262" {
		t.Errorf("cast item = %+v", castItem)
	}
	crew, _ := canonical["crew"].([]any)
	if len(crew) != 2 {
		t.Fatalf("crew = %+v, want 2 (director deduped, label excluded)", canonical["crew"])
	}
	crewItem, _ := crew[0].(map[string]any)
	if crewItem["department"] != "Directing" || crewItem["job"] != "Director" || crewItem["source_id"] != "60548" {
		t.Errorf("crew item = %+v", crewItem)
	}
	videos, _ := canonical["videos"].([]any)
	if len(videos) != 1 {
		t.Fatalf("videos = %+v, want 1 source", canonical["videos"])
	}
	videoItem, _ := videos[0].(map[string]any)
	if videoItem["key"] != "unfzfe8f9NI" || videoItem["site"] != "YouTube" || videoItem["url"] != "https://www.youtube.com/watch?v=unfzfe8f9NI" {
		t.Errorf("video item = %+v", videoItem)
	}
	sources, _ := ns["sources"].([]any)
	if len(sources) != 1 {
		t.Errorf("extension sources = %+v", ns["sources"])
	}
	links, _ := canonical["external_links"].(map[string]any)
	if links["imvdb"] != "https://imvdb.com/video/abba/mamma-mia" {
		t.Errorf("external_links = %+v", links)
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

func TestVideosCanonicalRejectsUnsafeOrUnknownSources(t *testing.T) {
	raw := []byte(`{"id":1,"song_title":"Clip","sources":[{"source":"youtube","source_slug":"youtube","source_data":"http://evil.example/watch?v=abcDEF12345"},{"source":"youtube","source_slug":"youtube","source_data":"javascript:alert(1)"},{"source":"image","source_slug":"image","source_data":"abc"},{"source":"vimeo","source_slug":"vimeo","source_data":"https://vimeo.com/12345"}]}`)
	canonical, err := New(Credencial{}, nil, "http://127.0.0.1:1").MapearDetalhe(raw)
	if err != nil {
		t.Fatalf("MapearDetalhe: %v", err)
	}
	videos, _ := canonical["videos"].([]any)
	if len(videos) != 1 {
		t.Fatalf("videos = %+v, want only the safe Vimeo source", canonical["videos"])
	}
	v, _ := videos[0].(map[string]any)
	if v["key"] != "12345" || v["url"] != "https://vimeo.com/12345" {
		t.Errorf("video = %+v", v)
	}
	if got := imvdbDepartment("Sound Designer", ""); got != "Sound" {
		t.Errorf("Sound Designer department = %q, want Sound", got)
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
	raw := []byte(`{"id":123456789012,"song_title":"Mamma Mia","year":1975,"artists":[{"name":"ABBA"}],"credits":[{"entity_name":"Lasse Hallström","role":"Director"},{"entity_name":"Agnetha Fältskog","role":"Actor","cast_roles":["Herself"]}]}`)
	canonical, err := New(Credencial{}, nil, "http://127.0.0.1:1").MapearDetalhe(raw)
	if err != nil {
		t.Fatalf("MapearDetalhe: %v", err)
	}
	ext, _ := canonical["extension_data"].(map[string]any)
	ns, _ := ext["plugin.imvdb@1"].(map[string]any)
	if ns["director"] != "Lasse Hallström" {
		t.Errorf("director = %v, want Lasse Hallström", ns["director"])
	}
	cast, _ := canonical["cast"].([]any)
	if len(cast) != 1 {
		t.Fatalf("cast = %+v, want 1 legacy actor", canonical["cast"])
	}
	crew, _ := canonical["crew"].([]any)
	if len(crew) != 1 {
		t.Fatalf("crew = %+v, want only the director", canonical["crew"])
	}
}

func TestCreditsDepartmentAndSourceURLSafety(t *testing.T) {
	raw := []byte(`{"id":1,"song_title":"Clip","url":"javascript:alert(1)","sources":[{"source":"youtube","source_slug":"youtube","source_data":"https://www.youtube.com/watch?v=abcDEF12345"}],"credits":{"crew":[{"position_name":"Director of Photography","entity_name":"Roger Deakins"},{"position_name":"Art Director","entity_name":"Art Person"}]}}`)
	canonical, err := New(Credencial{}, nil, "http://127.0.0.1:1").MapearDetalhe(raw)
	if err != nil {
		t.Fatalf("MapearDetalhe: %v", err)
	}
	crew, _ := canonical["crew"].([]any)
	if len(crew) != 2 {
		t.Fatalf("crew = %+v", crew)
	}
	deps := map[string]string{}
	for _, item := range crew {
		m, _ := item.(map[string]any)
		name, _ := m["name"].(string)
		dep, _ := m["department"].(string)
		deps[name] = dep
	}
	if deps["Roger Deakins"] != "Camera" || deps["Art Person"] != "Art" {
		t.Errorf("departments = %+v", deps)
	}
	if _, ok := canonical["external_links"]; ok {
		t.Errorf("unsafe imvdb URL should be omitted: %+v", canonical["external_links"])
	}
	videos, _ := canonical["videos"].([]any)
	if len(videos) != 1 {
		t.Fatalf("videos = %+v, want 1", canonical["videos"])
	}
	v, _ := videos[0].(map[string]any)
	if v["url"] != "https://www.youtube.com/watch?v=abcDEF12345" || v["key"] != "abcDEF12345" {
		t.Errorf("video = %+v, want normalized key and canonical URL", v)
	}
}
