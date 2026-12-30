package fanartplugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/fanarttv"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

const (
	helperEnv        = "FANARTPLUGIN_TEST_HELPER"
	helperBaseURLEnv = "FANARTPLUGIN_TEST_BASE_URL"
)

// TestMain doubles as the plugin helper process for the host integration
// tests: with helperEnv set, it serves the fanart.tv plugin over stdio instead
// of running the unit tests.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		client := fanarttv.New(fanarttv.Credencial{}, nil, os.Getenv(helperBaseURLEnv))
		if err := Serve(context.Background(), ServeConfig{Version: "test", Client: client}); err != nil {
			fmt.Fprintln(os.Stderr, "fanartplugin helper:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func helperEnvSlice(baseURL string) []string {
	env := []string{helperEnv + "=1", helperBaseURLEnv + "=" + baseURL}
	for _, key := range []string{"PATH", "HOME", "TZ", "TMPDIR"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func capabilityAsserts(p provider.Provider) map[string]bool {
	_, artwork := p.(provider.ArteProvider)
	_, active := p.(provider.ArteProviderAtivo)
	_, artworkType := p.(provider.ArtworkTypeProvider)
	_, availability := p.(provider.ArtworkAvailabilityProvider)
	return map[string]bool{
		pluginwire.CapabilityArtwork: artwork && active && artworkType && availability,
	}
}

func TestHostFacadeAndRoundTrip(t *testing.T) {
	srv, log := newArtworkTestServer(t)

	var cfgMu sync.Mutex
	cfg := json.RawMessage(`{"api_key":"host-key-1","tipos":"movie,tv,artista"}`)
	getConfig := func() json.RawMessage {
		cfgMu.Lock()
		defer cfgMu.Unlock()
		return append(json.RawMessage(nil), cfg...)
	}
	setConfig := func(raw string) {
		cfgMu.Lock()
		cfg = json.RawMessage(raw)
		cfgMu.Unlock()
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	host, err := pluginhost.Open(ctx, pluginhost.Options{
		Path:           exe,
		Args:           []string{"plugin", "fanarttv"},
		Env:            helperEnvSlice(srv.URL),
		Config:         getConfig,
		RestartBackoff: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("pluginhost.Open: %v", err)
	}
	t.Cleanup(func() { _ = host.Close() })

	if host.Nome() != "fanarttv" {
		t.Fatalf("Nome() = %q, want fanarttv", host.Nome())
	}
	info := host.Info()
	if info.Name != "fanarttv" || info.Protocol != pluginwire.ProtocolVersion {
		t.Errorf("Info() = %+v", info)
	}
	wantCaps := Capabilities()
	gotCaps := host.Capabilities()
	sort.Strings(wantCaps)
	sort.Strings(gotCaps)
	if strings.Join(gotCaps, ",") != strings.Join(wantCaps, ",") {
		t.Errorf("Capabilities() = %v, want %v", gotCaps, wantCaps)
	}
	for name, ok := range capabilityAsserts(host) {
		if !ok {
			t.Errorf("host facade does not implement advertised capability %q", name)
		}
	}
	arte, ok := host.(provider.ArteProvider)
	if !ok {
		t.Fatal("host facade does not implement provider.ArteProvider")
	}
	active, ok := host.(provider.ArteProviderAtivo)
	if !ok {
		t.Fatal("host facade does not implement provider.ArteProviderAtivo")
	}
	artType, ok := host.(provider.ArtworkTypeProvider)
	if !ok {
		t.Fatal("host facade does not implement provider.ArtworkTypeProvider")
	}
	availability, ok := host.(provider.ArtworkAvailabilityProvider)
	if !ok {
		t.Fatal("host facade does not implement provider.ArtworkAvailabilityProvider")
	}
	if !artType.SupportsArtworkType("movie") || !artType.SupportsArtworkType("tv") || !artType.SupportsArtworkType("artista") {
		t.Error("host facade should accept the types fanart.tv serves and the config enables")
	}
	if artType.SupportsArtworkType("album") || artType.SupportsArtworkType("custom-type") {
		t.Error("host facade must report types outside fanart.tv/tipos unavailable")
	}
	if !availability.ArtworkAvailableForType("movie") || availability.ArtworkAvailableForType("album") {
		t.Error("host facade must honor the plugin's type-aware availability")
	}
	idsProvider, ok := host.(provider.ArtworkIDProvider)
	if !ok {
		t.Fatal("host facade does not implement provider.ArtworkIDProvider")
	}
	if !idsProvider.ArtworkIDsUsable(ctx, provider.ExternalIDs{Tmdb: "603"}, "movie") {
		t.Error("host facade should accept movie ids")
	}
	if idsProvider.ArtworkIDsUsable(ctx, provider.ExternalIDs{Tmdb: "3370"}, "tv") {
		t.Error("host facade should reject tv without tvdb")
	}
	if !idsProvider.ArtworkIDsUsable(ctx, provider.ExternalIDs{Tvdb: "71663"}, "tv") {
		t.Error("host facade should accept tv ids with tvdb")
	}
	if _, ok := host.(provider.ColecaoProvider); ok {
		t.Error("artwork-only host should not implement collection capability")
	}

	p := provider.Provider(host)
	if results, err := p.Buscar(ctx, "Matrix", "movie", "en"); err != nil || len(results) != 0 {
		t.Errorf("core Buscar = %v, %v; want empty nil", results, err)
	}
	if raw, err := p.BuscarDetalhe(ctx, "603", "movie", nil); err != nil || string(raw) != `{}` {
		t.Errorf("core BuscarDetalhe = %s, %v; want {}", raw, err)
	}
	if mapped, err := p.MapearDetalhe(json.RawMessage(`{}`)); err != nil || len(mapped) != 0 {
		t.Errorf("core MapearDetalhe = %v, %v; want empty map", mapped, err)
	}

	artworks, err := arte.BuscarArtes(ctx, provider.ExternalIDs{Tmdb: "603"}, "movie", []string{"en"})
	if err != nil {
		t.Fatalf("BuscarArtes: %v", err)
	}
	if len(artworks) != 4 {
		t.Fatalf("BuscarArtes = %+v, want 4 artworks", artworks)
	}
	hasPoster := false
	for _, a := range artworks {
		if a.Kind == "poster" {
			hasPoster = true
		}
	}
	if !hasPoster {
		t.Errorf("BuscarArtes = %+v, want at least one poster", artworks)
	}
	if got := log.last(); got.path != "/movies/603" || got.apiKey != "host-key-1" {
		t.Errorf("first request = %+v", got)
	}
	if !active.ArtesDisponiveis() {
		t.Error("ArtesDisponiveis() = false with a configured key")
	}

	_, err = arte.BuscarArtes(ctx, provider.ExternalIDs{Tmdb: "500"}, "movie", nil)
	var providerErr *pluginhost.ProviderError
	if !errors.As(err, &providerErr) {
		t.Fatalf("500 error = %v (%T), want *pluginhost.ProviderError", err, err)
	}
	if providerErr.Code != "fanarttv_error" {
		t.Errorf("500 ProviderError code = %q, want fanarttv_error", providerErr.Code)
	}

	// Live credential (ADR-0056): clearing the key makes the provider report
	// unavailable and answer nothing without hitting the network.
	setConfig(`{"api_key":"","tipos":""}`)
	if active.ArtesDisponiveis() {
		t.Error("ArtesDisponiveis() = true after clearing the key")
	}
	before := log.count()
	artworks, err = arte.BuscarArtes(ctx, provider.ExternalIDs{Tmdb: "603"}, "movie", nil)
	if err != nil {
		t.Fatalf("BuscarArtes unconfigured: %v", err)
	}
	if len(artworks) != 0 {
		t.Errorf("unconfigured BuscarArtes = %+v, want empty", artworks)
	}
	if log.count() != before {
		t.Errorf("unconfigured BuscarArtes reached the network: %d -> %d", before, log.count())
	}

	setConfig(`{"api_key":"host-key-2","tipos":"movie"}`)
	artworks, err = arte.BuscarArtes(ctx, provider.ExternalIDs{Tmdb: "603"}, "movie", nil)
	if err != nil {
		t.Fatalf("BuscarArtes updated key: %v", err)
	}
	if len(artworks) != 4 {
		t.Errorf("updated BuscarArtes = %+v, want 4", artworks)
	}
	if got := log.last(); got.apiKey != "host-key-2" {
		t.Errorf("request after config change = %+v", got)
	}
	if !active.ArtesDisponiveis() {
		t.Error("ArtesDisponiveis() = false after configuring a new key")
	}
	if !availability.ArtworkAvailableForType("movie") {
		t.Error("ArtworkAvailableForType(movie) = false with tipos=movie and a key")
	}
	if availability.ArtworkAvailableForType("tv") || availability.ArtworkAvailableForType("artista") ||
		availability.ArtworkAvailableForType("album") {
		t.Error("ArtworkAvailableForType must be false for types outside the configured tipos")
	}
	if !artType.SupportsArtworkType("movie") || artType.SupportsArtworkType("tv") {
		t.Error("host facade SupportsArtworkType must honor the plugin's configured tipos")
	}

	setConfig(`{"api_key":"","tipos":"movie"}`)
	if active.ArtesDisponiveis() {
		t.Error("ArtesDisponiveis() = true after clearing the key")
	}
	if availability.ArtworkAvailableForType("movie") || artType.SupportsArtworkType("movie") {
		t.Error("type-aware availability must be false without a configured key")
	}
}

func TestHostOpenRejectsConfigMissingFields(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err = pluginhost.Open(ctx, pluginhost.Options{
		Path:           exe,
		Args:           []string{"plugin", "fanarttv"},
		Env:            helperEnvSlice("http://127.0.0.1:1"),
		Config:         func() json.RawMessage { return json.RawMessage(`{}`) },
		RestartBackoff: 10 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("Open succeeded with a config that omits both fields")
	}
	var providerErr *pluginhost.ProviderError
	if !errors.As(err, &providerErr) {
		t.Fatalf("Open error = %v (%T), want *pluginhost.ProviderError", err, err)
	}
	if providerErr.Code != "config_error" {
		t.Errorf("Open error code = %q, want config_error", providerErr.Code)
	}
}
