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
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tvdb"
	"github.com/rafaelvieiras/my-media-db/internal/server"
)

// pluginHostStub is a pluginhost.Host whose parse methods always fail, standing
// in for a dead child; the codec registry must expose the error instead of
// falling back to an in-process implementation (ADR-0063).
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

// TestCodecProvidersReusesRegisteredInstances covers ADR-0024/ADR-0063: the
// codec registry reuses the SAME provider instance registered for search, so
// the bundled plugin hosts parse cached payloads through the same process.
// Registered external providers are appended after the bundled slots.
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
	if len(got) != 2 {
		t.Fatalf("len(codecProviders) = %d, want 2 (tmdb + tvdb fallback)", len(got))
	}
	if got[0] != last {
		t.Errorf("codec tmdb = %v, want the last registration", got[0])
	}
	if _, ok := got[1].(*tvdb.Client); !ok {
		t.Errorf("tvdb fallback type = %T, want *tvdb.Client", got[1])
	}
}

// TestCodecProvidersHasNoBundledFallbacks covers ADR-0063: TMDB and fanart.tv
// have no in-process fallback, so the codec registry contains them only when
// their plugin hosts were registered for search; TheTVDB keeps its in-process
// parse fallback with an empty credential.
func TestCodecProvidersHasNoBundledFallbacks(t *testing.T) {
	got := codecProviders(nil)
	if len(got) != 1 {
		t.Fatalf("len(codecProviders(nil)) = %d, want 1 (tvdb fallback only)", len(got))
	}
	if _, ok := got[0].(*tvdb.Client); !ok {
		t.Errorf("fallback tvdb type = %T, want *tvdb.Client", got[0])
	}
	for _, p := range got {
		if p.Nome() == "tmdb" || p.Nome() == "fanarttv" {
			t.Errorf("unexpected bundled fallback %q in codec registry", p.Nome())
		}
	}

	tmdbStub := &stubProvider{}
	partial := codecProviders([]provider.Provider{tmdbStub})
	if len(partial) != 2 {
		t.Fatalf("len(codecProviders(tmdb)) = %d, want 2 (tmdb + tvdb fallback)", len(partial))
	}
	if partial[0] != tmdbStub {
		t.Error("registered tmdb instance was not reused")
	}
	if partial[1] == nil || partial[1].Nome() != "tvdb" {
		t.Errorf("missing tvdb fallback: %v", partial)
	}

	fanartStub := &stubProvider{name: "fanarttv"}
	both := codecProviders([]provider.Provider{tmdbStub, fanartStub})
	if len(both) != 3 || both[0] != tmdbStub || both[1].Nome() != "tvdb" || both[2] != fanartStub {
		t.Fatalf("codecProviders(tmdb, fanarttv) = %v, want [tmdb tvdb fanarttv]", both)
	}
}

// TestCodecProvidersAppendsExternalPlugins covers ADR-0062/ADR-0063: external
// plugin providers enter the codec registry (same instance, appended after the
// bundled slots) without any in-process fallback wrapper.
func TestCodecProvidersAppendsExternalPlugins(t *testing.T) {
	tmdbStub := &stubProvider{}
	extHost := &pluginHostStub{}
	extHost.name = "extplugin"
	other := &stubProvider{name: "other"}

	got := codecProviders([]provider.Provider{tmdbStub, extHost, other})
	if len(got) != 4 {
		t.Fatalf("len(codecProviders) = %d, want 4 (tmdb + tvdb fallback + 2 external)", len(got))
	}
	if got[0] != tmdbStub {
		t.Errorf("tmdb codec = %v, want the registered tmdb instance", got[0])
	}
	if got[2] != extHost {
		t.Errorf("external codec = %v, want the registered extplugin host", got[2])
	}
	if got[3] != other {
		t.Errorf("external codec[3] = %v, want the registered other provider", got[3])
	}
}

// TestMontarOpcoesServerCodecRegistryUsesRegisteredTMDB proves the wiring
// end-to-end inside the boot options: an entity read that maps an already cached
// media_external payload calls MapearDetalhe on the SAME tmdb instance the
// providers builder registered for search, and the mapped title reaches the
// response.
func TestMontarOpcoesServerCodecRegistryUsesRegisteredTMDB(t *testing.T) {
	t.Setenv("MYMEDIADB_FAKE_PROVIDER", "")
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
