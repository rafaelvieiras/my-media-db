package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
)

func TestListLibraryTypesReturnsBuiltins(t *testing.T) {
	h := setupLibraryServer(t)
	rec := do(t, h, http.MethodGet, "/api/v1/library/types", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/library/types status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var body libraryTypeListDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, rec.Body.String())
	}
	if len(body.Items) != 2 {
		t.Fatalf("items = %+v, want movie and tv", body.Items)
	}
	if body.Items[0].Type != "movie" || body.Items[0].ContentType != "movie" || body.Items[0].EntityType != "movie" {
		t.Errorf("movie descriptor = %+v", body.Items[0])
	}
	if body.Items[1].Type != "tv" || body.Items[1].ContentType != "series" || body.Items[1].EntityType != "tv" {
		t.Errorf("tv descriptor = %+v", body.Items[1])
	}
}

type libraryTypeManagerFake struct {
	fakePluginManager
	descriptors []librarytype.Descriptor
}

func (f *libraryTypeManagerFake) LibraryTypes(context.Context) []librarytype.Descriptor {
	return f.descriptors
}

func TestListLibraryTypesAddsPluginsWithoutShadowingCore(t *testing.T) {
	m := &libraryTypeManagerFake{descriptors: []librarytype.Descriptor{
		{Type: "movie", Name: "Hijacked"},
		{Type: "music_video", ContentType: "music_video", EntityType: "music_video", Name: "Music Videos", Namespace: "plugin.imvdb@1"},
		{Type: "music_video", Name: "Duplicate"},
		{Type: ""},
	}}
	h := setupPluginsServer(t, m)
	rec := do(t, h, http.MethodGet, "/api/v1/library/types", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var body libraryTypeListDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Items) != 3 {
		t.Fatalf("items = %+v, want movie, tv and music_video", body.Items)
	}
	if body.Items[0].Name != "Movies" || body.Items[1].Type != "tv" {
		t.Errorf("core descriptors changed: %+v", body.Items)
	}
	if body.Items[2].Type != "music_video" || body.Items[2].Name != "Music Videos" {
		t.Errorf("plugin descriptor = %+v", body.Items[2])
	}
}
