package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
	"github.com/rafaelvieiras/my-media-db/internal/provider/imvdb"
	"github.com/rafaelvieiras/my-media-db/internal/provider/imvdbplugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
	"github.com/rafaelvieiras/my-media-db/internal/server"
)

// libraryTypePluginManager is the minimal plugin manager fake: the journey only
// needs the library type binding, the management API is not exercised here.
type libraryTypePluginManager struct {
	bindings []librarytype.Binding
}

func (m *libraryTypePluginManager) List(context.Context) (pluginapi.ListResult, error) {
	return pluginapi.ListResult{}, nil
}
func (m *libraryTypePluginManager) Get(context.Context, string) (pluginapi.Detail, error) {
	return pluginapi.Detail{}, nil
}
func (m *libraryTypePluginManager) Install(context.Context, string) (pluginapi.Detail, error) {
	return pluginapi.Detail{}, nil
}
func (m *libraryTypePluginManager) Uninstall(context.Context, string) error { return nil }
func (m *libraryTypePluginManager) SetEnabled(context.Context, string, bool) (pluginapi.Detail, error) {
	return pluginapi.Detail{}, nil
}
func (m *libraryTypePluginManager) PutConfig(context.Context, string, map[string]*string) (pluginapi.Detail, error) {
	return pluginapi.Detail{}, nil
}
func (m *libraryTypePluginManager) LibraryTypeBindings(context.Context) []librarytype.Binding {
	return m.bindings
}
func (m *libraryTypePluginManager) LibraryTypes(context.Context) []librarytype.Descriptor {
	out := make([]librarytype.Descriptor, 0, len(m.bindings))
	for _, binding := range m.bindings {
		out = append(out, binding.Descriptor)
	}
	return out
}

// TestJornadaMusicVideoPlugin covers the music video vertical end to end: the
// library_type plugin binding, the dynamic type registry, the generic scanner
// path with both layouts, IMVDb search/detail enrich via auto-match and the
// deterministic embedded-id import path.
func TestJornadaMusicVideoPlugin(t *testing.T) {
	var searches int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/") && r.Header.Get("IMVDB-APP-KEY") != "e2e-key" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch {
		case r.URL.Path == "/api/v1/search/videos":
			searches++
			_, _ = w.Write([]byte(`{"results":[{"id":111111111111,"song_title":"Mamma Mia","year":1975,"image":{"o":"http://` + r.Host + `/img.jpg"},"artists":[{"name":"ABBA"}]}]}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/video/"):
			_, _ = w.Write([]byte(`{"id":111111111111,"song_title":"Mamma Mia","year":1975,"image":{"o":"http://` + r.Host + `/img.jpg"},"artists":[{"name":"ABBA"}]}`))
		case r.URL.Path == "/img.jpg":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngFixture)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := imvdb.New(imvdb.Credencial{APIKey: "e2e-key"}, srv.Client(), srv.URL+"/api/v1")
	handler := imvdbplugin.NewHandler(client)
	if err := handler.Configure(json.RawMessage(`{"api_key":"e2e-key"}`)); err != nil {
		t.Fatalf("Configure plugin: %v", err)
	}
	ctx := context.Background()
	descriptor, err := handler.Describe(ctx)
	if err != nil {
		t.Fatalf("Describe plugin: %v", err)
	}
	// Exercise the plugin wire handler for the library_type and provider
	// methods against the fixture server (same RPC surface the bundled child
	// serves over stdio).
	if _, err := handler.Handle(ctx, pluginwire.MethodLibraryTypeDescribe, json.RawMessage(`{}`)); err != nil {
		t.Fatalf("plugin describe RPC: %v", err)
	}
	classifyParams, _ := json.Marshal(pluginwire.LibraryTypeClassifyParams{Files: []librarytype.FileFact{{Path: "ABBA - Mamma Mia (1975).mp4", Name: "ABBA - Mamma Mia (1975)"}}})
	if _, err := handler.Handle(ctx, pluginwire.MethodLibraryTypeClassify, classifyParams); err != nil {
		t.Fatalf("plugin classify RPC: %v", err)
	}
	searchParams, _ := json.Marshal(pluginwire.SearchParams{Query: "Mamma Mia", Type: "music_video"})
	if _, err := handler.Handle(ctx, pluginwire.MethodSearch, searchParams); err != nil {
		t.Fatalf("plugin search RPC: %v", err)
	}
	detailParams, _ := json.Marshal(pluginwire.DetailParams{SourceID: "111111111111", Type: "music_video"})
	detailRaw, err := handler.Handle(ctx, pluginwire.MethodDetail, detailParams)
	if err != nil {
		t.Fatalf("plugin detail RPC: %v", err)
	}
	if payload, ok := detailRaw.(pluginwire.DetailPayload); ok {
		mapParams, _ := json.Marshal(pluginwire.PayloadParams{Payload: payload.Payload})
		if _, err := handler.Handle(ctx, pluginwire.MethodMapDetail, mapParams); err != nil {
			t.Fatalf("plugin map_detail RPC: %v", err)
		}
	}
	availableParams, _ := json.Marshal(pluginwire.ArtworkAvailableParams{Type: "music_video"})
	if _, err := handler.Handle(ctx, pluginwire.MethodArtworkAvailable, availableParams); err != nil {
		t.Fatalf("plugin artwork_available RPC: %v", err)
	}
	idsParams, _ := json.Marshal(pluginwire.ArtworkIDsUsableParams{IDs: pluginwire.ExternalIDs{Imvdb: "111111111111"}, Type: "music_video"})
	if _, err := handler.Handle(ctx, pluginwire.MethodArtworkIDsUsable, idsParams); err != nil {
		t.Fatalf("plugin artwork_ids_usable RPC: %v", err)
	}
	supportsParams, _ := json.Marshal(pluginwire.SupportsEntityTypeParams{Type: "music_video"})
	if _, err := handler.Handle(ctx, pluginwire.MethodSupportsEntityType, supportsParams); err != nil {
		t.Fatalf("plugin supports_entity_type RPC: %v", err)
	}
	mgr := &libraryTypePluginManager{bindings: []librarytype.Binding{{Descriptor: descriptor, Provider: handler}}}
	c := novoHarnessComOpcoes(t, server.WithSearchProvider(client), server.WithPluginManager(mgr))

	// The dynamic registry lists the plugin type.
	types := c.obj(http.MethodGet, "/api/v1/library/types", nil, http.StatusOK)
	found := false
	for _, raw := range types["items"].([]any) {
		if item, ok := raw.(map[string]any); ok && item["type"] == "music_video" {
			found = item["content_type"] == "music_video" && item["namespace"] == "plugin.imvdb@1"
		}
	}
	if !found {
		t.Fatalf("music_video descriptor not listed: %v", types)
	}

	root := t.TempDir()
	escreverVideo(t, filepath.Join(root, "ABBA - Mamma Mia (1975)", "ABBA - Mamma Mia (1975) - 1080p.mkv"))
	escreverVideo(t, filepath.Join(root, "Queen - Bohemian Rhapsody (1975) [imvdb-222222222222].mp4"))
	src := c.obj(http.MethodPost, "/api/v1/library",
		map[string]string{"path": root, "type": "music_video", "content_type": "music_video"}, http.StatusCreated)
	c.esperarScan(str(t, src, "id"))
	if searches == 0 {
		t.Fatal("IMVDb search was not called during auto-match")
	}

	// The folder clip was identified by the IMVDb search and carries the artist
	// in the plugin extension_data namespace.
	list := c.obj(http.MethodGet, "/api/v1/entities?type=music_video", nil, http.StatusOK)
	items, _ := list["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("music_video entities = %d, want 2", len(items))
	}
	var foundMamma, foundEmbedded bool
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		ent := c.obj(http.MethodGet, "/api/v1/entities/"+str(t, item, "id"), nil, http.StatusOK)
		switch item["title"] {
		case "Mamma Mia":
			foundMamma = true
			if idExterno(t, ent, "imvdb") != "111111111111" {
				t.Errorf("external_ids.imvdb = %v", ent["external_ids"])
			}
			ext, _ := ent["extension_data"].(map[string]any)
			ns, _ := ext["plugin.imvdb@1"].(map[string]any)
			if ns["artist"] != "ABBA" {
				t.Errorf("extension_data = %v", ent["extension_data"])
			}
			if ent["poster_url"] == nil {
				t.Error("poster_url empty after enrich")
			}
		case "Bohemian Rhapsody":
			foundEmbedded = true
			if idExterno(t, ent, "imvdb") != "222222222222" {
				t.Errorf("embedded external_ids.imvdb = %v", ent["external_ids"])
			}
		}
	}
	if !foundMamma || !foundEmbedded {
		t.Fatalf("entities missing: mamma=%v embedded=%v (%v)", foundMamma, foundEmbedded, items)
	}

	// External search filtered by the plugin type and the review auto-match
	// endpoint remain usable for the new type.
	search := c.obj(http.MethodGet, "/api/v1/search?q=Mamma%20Mia&type=music_video", nil, http.StatusOK)
	if externos, _ := search["external"].([]any); len(externos) == 0 {
		t.Errorf("external search for music_video returned none: %v", search)
	}
	mammaID := ""
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		if item["title"] == "Mamma Mia" {
			mammaID = str(t, item, "id")
		}
	}
	if mammaID != "" {
		c.obj(http.MethodPost, "/api/v1/entities/"+mammaID+"/auto-match", nil, http.StatusOK)
		c.obj(http.MethodGet, "/api/v1/entities/"+mammaID+"/artwork", nil, http.StatusOK)
		c.obj(http.MethodGet, "/api/v1/entities/"+mammaID+"/files", nil, http.StatusOK)
		c.obj(http.MethodPost, "/api/v1/entities/"+mammaID+"/materialize-missing-media", nil, http.StatusOK)
	}
	// Import by id remains idempotent.
	imp := c.obj(http.MethodPost, "/api/v1/import",
		map[string]string{"source": "imvdb", "source_id": "333333333333", "type": "music_video"}, http.StatusCreated)
	id := str(t, imp, "id")
	again := c.obj(http.MethodPost, "/api/v1/import",
		map[string]string{"source": "imvdb", "source_id": "333333333333", "type": "music_video"}, http.StatusOK)
	if str(t, again, "id") != id {
		t.Errorf("reimport created a new entity: %q != %q", str(t, again, "id"), id)
	}
}
