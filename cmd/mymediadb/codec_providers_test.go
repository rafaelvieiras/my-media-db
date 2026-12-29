package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/integration"
	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/fanarttv"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdb"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tvdb"
	"github.com/rafaelvieiras/my-media-db/internal/server"
)

// pluginHostStub is a pluginhost.Host whose parse methods always fail, standing
// in for a dead child; the codec wrapper must fall back to the in-process client.
type pluginHostStub struct {
	stubProvider
}

func (*pluginHostStub) Info() plugin.Info             { return plugin.Info{Name: "tmdb", Protocol: 1} }
func (*pluginHostStub) Capabilities() []string        { return []string{"similar", "tvdb_cross"} }
func (*pluginHostStub) Status() plugin.Status         { return plugin.Status{} }
func (*pluginHostStub) Restart(context.Context) error { return nil }

func (s *pluginHostStub) MapearDetalhe(json.RawMessage) (map[string]any, error) {
	s.mapCalls++
	return nil, errors.New("plugin_transport: broken pipe")
}

func (s *pluginHostStub) Similares(json.RawMessage) ([]provider.Similar, error) {
	return nil, errors.New("plugin_transport: broken pipe")
}

var _ pluginhost.Host = (*pluginHostStub)(nil)
var _ provider.SimilarProvider = (*pluginHostStub)(nil)

// TestCodecProvidersReusesRegisteredInstances covers the phase-3 rule: the
// codec registry (ADR-0024) reuses the SAME provider instance already registered
// for search, so with a plugin-backed TMDB the cached-payload parse travels
// through the plugin host instead of a second in-process TMDB client. Names not
// registered for search are still filled in-process (registry always populated),
// and registered external providers are appended after the fixed codecs.
func TestCodecProvidersReusesRegisteredInstances(t *testing.T) {
	tmdbStub := &stubProvider{}
	tvdbStub := &stubProvider{name: "tvdb"}
	fanartStub := &stubProvider{name: "fanarttv"}
	musicStub := &stubProvider{name: "musicbrainz"}

	got := codecProviders([]provider.Provider{tmdbStub, tvdbStub, fanartStub, musicStub})
	if len(got) != 4 {
		t.Fatalf("len(codecProviders) = %d, want 4 (tmdb, tvdb, fanarttv, musicbrainz)", len(got))
	}
	if got[0] != tmdbStub || got[1] != tvdbStub || got[2] != fanartStub || got[3] != musicStub {
		t.Errorf("codecProviders did not reuse the registered instances: %v", got)
	}
	for i, want := range []string{"tmdb", "tvdb", "fanarttv", "musicbrainz"} {
		if got[i].Nome() != want {
			t.Errorf("codecProviders[%d].Nome() = %q, want %q", i, got[i].Nome(), want)
		}
	}
}

// TestCodecProvidersLastRegistrationWins mirrors provider.Registry.Registrar:
// a duplicate name resolves to the last registration in both registries.
func TestCodecProvidersLastRegistrationWins(t *testing.T) {
	first := &stubProvider{}
	last := &stubProvider{}
	got := codecProviders([]provider.Provider{first, last})
	if len(got) != 3 {
		t.Fatalf("len(codecProviders) = %d, want 3", len(got))
	}
	if got[0] != last {
		t.Errorf("codec tmdb = %v, want the last registration", got[0])
	}
}

// TestCodecProvidersFallsBackToInProcess covers the ADR-0024 guarantee that the
// codec registry is always populated: when no search provider was registered
// (or a name is missing), the in-process clients fill the gap with empty
// credentials -- parse only, never a live search.
func TestCodecProvidersFallsBackToInProcess(t *testing.T) {
	got := codecProviders(nil)
	if len(got) != 3 {
		t.Fatalf("len(codecProviders(nil)) = %d, want 3", len(got))
	}
	if _, ok := got[0].(*tmdb.Client); !ok {
		t.Errorf("fallback tmdb type = %T, want *tmdb.Client", got[0])
	}
	if _, ok := got[1].(*tvdb.Client); !ok {
		t.Errorf("fallback tvdb type = %T, want *tvdb.Client", got[1])
	}
	if _, ok := got[2].(*fanarttv.Client); !ok {
		t.Errorf("fallback fanarttv type = %T, want *fanarttv.Client", got[2])
	}
	for i, want := range []string{"tmdb", "tvdb", "fanarttv"} {
		if got[i].Nome() != want {
			t.Errorf("fallback[%d].Nome() = %q, want %q", i, got[i].Nome(), want)
		}
	}
	// A registered tmdb only: tvdb and fanarttv still come from the fallback.
	tmdbStub := &stubProvider{}
	partial := codecProviders([]provider.Provider{tmdbStub})
	if len(partial) != 3 {
		t.Fatalf("len(codecProviders(partial)) = %d, want 3", len(partial))
	}
	if partial[0] != tmdbStub {
		t.Error("registered tmdb instance was not reused")
	}
	if partial[1] == nil || partial[1].Nome() != "tvdb" || partial[2] == nil || partial[2].Nome() != "fanarttv" {
		t.Errorf("missing fallback codecs: %v", partial)
	}
}

// TestCodecProvidersAppendsExternalPluginWithoutParseFallback covers the
// ADR-0062 rule: external plugin providers enter the codec registry (same
// instance, appended after tmdb/tvdb/fanarttv) but are never wrapped in the
// tmdb parseFallback.
func TestCodecProvidersAppendsExternalPluginWithoutParseFallback(t *testing.T) {
	tmdbStub := &stubProvider{}
	extHost := &pluginHostStub{}
	extHost.name = "extplugin"
	other := &stubProvider{name: "other"}

	got := codecProviders([]provider.Provider{tmdbStub, extHost, other})
	if len(got) != 5 {
		t.Fatalf("len(codecProviders) = %d, want 5 (3 fixed + 2 external)", len(got))
	}
	if got[3] != extHost {
		t.Errorf("external codec = %v, want the registered extplugin host", got[3])
	}
	if _, wrapped := got[3].(*parseFallback); wrapped {
		t.Error("external plugin provider must not be wrapped in parseFallback")
	}
	if got[4] != other {
		t.Errorf("external codec[4] = %v, want the registered other provider", got[4])
	}
}

// TestCodecProvidersWrapsPluginWithParseFallback covers the ADR-0024 safety
// net: a plugin-backed tmdb in the codec registry must still parse cached
// payloads when the child cannot answer. The plugin is tried first and the
// in-process client answers the pure parse on failure; live calls stay plugin-only.
func TestCodecProvidersWrapsPluginWithParseFallback(t *testing.T) {
	host := &pluginHostStub{}
	got := codecProviders([]provider.Provider{host})
	if len(got) != 3 {
		t.Fatalf("len(codecProviders) = %d, want 3", len(got))
	}
	codec := got[0]
	if _, ok := codec.(*parseFallback); !ok {
		t.Fatalf("codec type = %T, want *parseFallback for a plugin host", codec)
	}

	payload := json.RawMessage(`{"id":1,"title":"Fallback Title","original_title":"Fallback Title","overview":"o","release_date":"2020-01-01"}`)
	campos, err := codec.MapearDetalhe(payload)
	if err != nil {
		t.Fatalf("MapearDetalhe with dead plugin: %v", err)
	}
	if host.mapCalls != 1 {
		t.Errorf("plugin MapearDetalhe calls = %d, want 1 (tried first)", host.mapCalls)
	}
	if campos == nil {
		t.Fatal("fallback MapearDetalhe returned nil map")
	}
	title, ok := campos["title"]
	if !ok {
		t.Fatalf("fallback map has no title: %v", campos)
	}
	if !strings.Contains(strings.Join(mapValues(title), " "), "Fallback Title") {
		t.Errorf("fallback title = %v, want it to contain Fallback Title", title)
	}

	// A failed parse on both sides still returns an error.
	if _, err := codec.MapearDetalhe(json.RawMessage(`not-json`)); err == nil {
		t.Error("MapearDetalhe on invalid payload = nil error, want error")
	}

	// Similares also falls back.
	if _, err := codec.(provider.SimilarProvider).Similares(payload); err != nil {
		t.Errorf("fallback Similares returned error: %v", err)
	}
}

func mapValues(v any) []string {
	switch m := v.(type) {
	case map[string]string:
		out := make([]string, 0, len(m))
		for _, v := range m {
			out = append(out, v)
		}
		return out
	case map[string]any:
		out := make([]string, 0, len(m))
		for _, v := range m {
			out = append(out, mapValues(v)...)
		}
		return out
	case string:
		return []string{m}
	default:
		return nil
	}
}

// TestMontarOpcoesServerCodecRegistryUsesRegisteredTMDB proves the wiring
// end-to-end inside the boot options: an entity read that maps an already cached
// media_external payload calls MapearDetalhe on the SAME tmdb instance the
// providers builder registered for search (the plugin host in plugin mode),
// instead of an in-process client, and the mapped title reaches the response.
func TestMontarOpcoesServerCodecRegistryUsesRegisteredTMDB(t *testing.T) {
	t.Setenv("MYMEDIADB_FAKE_PROVIDER", "")
	t.Setenv("MYMEDIADB_TMDB_PLUGIN", "")
	database := setupBancoTeste(t)
	base := t.TempDir()
	t.Setenv("MYMEDIADB_ASSETS_DIR", filepath.Join(base, "assets"))
	t.Setenv("MYMEDIADB_BACKUP_DIR", filepath.Join(base, "backups"))
	t.Setenv("MYMEDIADB_YTDLP_DIR", filepath.Join(base, "bin"))

	tmdbStub := &stubProvider{
		mapResult: map[string]any{"title": map[string]any{"en": "Stub Title"}},
	}
	builder := func(context.Context, *integration.Resolver) ([]provider.Provider, providerCloser, error) {
		return []provider.Provider{tmdbStub}, nil, nil
	}
	opts, closer, err := montarOpcoesServer(database, builder)
	if err != nil {
		t.Fatalf("montarOpcoesServer: %v", err)
	}
	t.Cleanup(func() { closeProviderCloser(closer) })

	handler, err := server.New("test", database, opts...).Handler()
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}

	ctx := context.Background()
	q := sqlcgen.New(database.Write)
	if _, err := q.CriarEntity(ctx, sqlcgen.CriarEntityParams{ID: "e1", Type: "movie", Title: "Cached Movie"}); err != nil {
		t.Fatalf("CriarEntity: %v", err)
	}
	if _, err := q.UpsertMediaExternal(ctx, sqlcgen.UpsertMediaExternalParams{
		ID: "me-e1", EntityID: "e1", Source: "tmdb",
		SourceID:    sql.NullString{String: "603", Valid: true},
		PayloadJson: sql.NullString{String: `{"title":"The Matrix"}`, Valid: true},
	}); err != nil {
		t.Fatalf("UpsertMediaExternal: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/entities/e1", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /entities/e1 status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if tmdbStub.mapCalls != 1 {
		t.Fatalf("MapearDetalhe calls on the registered tmdb provider = %d, want 1", tmdbStub.mapCalls)
	}
	if !strings.Contains(rec.Body.String(), "Stub Title") {
		t.Errorf("response body does not contain the parsed title: %s", rec.Body.String())
	}
}

// TestMontarOpcoesServerClosesCloserOnBuilderError covers the error path: a
// builder that opened a child and then failed must not leak it.
func TestMontarOpcoesServerClosesCloserOnBuilderError(t *testing.T) {
	t.Setenv("MYMEDIADB_FAKE_PROVIDER", "")
	t.Setenv("MYMEDIADB_TMDB_PLUGIN", "")
	database := setupBancoTeste(t)
	stub := &stubProvider{}
	builder := func(context.Context, *integration.Resolver) ([]provider.Provider, providerCloser, error) {
		return nil, stub, errors.New("builder failed")
	}
	_, closer, err := montarOpcoesServer(database, builder)
	if err == nil {
		t.Fatal("montarOpcoesServer succeeded, want the builder error")
	}
	if closer != nil {
		t.Errorf("closer = %v, want nil on error", closer)
	}
	if stub.closed != 1 {
		t.Errorf("child Close calls = %d, want 1 on builder error", stub.closed)
	}
}
