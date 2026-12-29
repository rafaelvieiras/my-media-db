package tmdbplugin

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
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdb"
)

const (
	helperEnv        = "TMDBPLUGIN_TEST_HELPER"
	helperBaseURLEnv = "TMDBPLUGIN_TEST_BASE_URL"
)

// TestMain doubles as the plugin helper process for the host integration
// tests: with helperEnv set, it serves the TMDB plugin over stdio instead of
// running the unit tests.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		client := tmdb.New(tmdb.Credencial{}, nil, os.Getenv(helperBaseURLEnv))
		if err := Serve(context.Background(), ServeConfig{Version: "test", Client: client}); err != nil {
			fmt.Fprintln(os.Stderr, "tmdbplugin helper:", err)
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
	_, collection := p.(provider.ColecaoProvider)
	_, altTitles := p.(provider.TituloAlternativoProvider)
	_, series := p.(provider.SerieProvider)
	_, seriesRich := p.(provider.SerieRicoProvider)
	_, tvdbCross := p.(provider.TvdbCruzadoProvider)
	_, similar := p.(provider.SimilarProvider)
	_, person := p.(provider.PessoaProvider)
	_, idResolver := p.(provider.ResolvedorDeID)
	return map[string]bool{
		pluginwire.CapabilityCollection:        collection,
		pluginwire.CapabilityAlternativeTitles: altTitles,
		pluginwire.CapabilitySeries:            series,
		pluginwire.CapabilitySeriesRich:        seriesRich,
		pluginwire.CapabilityTvdbCross:         tvdbCross,
		pluginwire.CapabilitySimilar:           similar,
		pluginwire.CapabilityPerson:            person,
		pluginwire.CapabilityIDResolver:        idResolver,
	}
}

func TestHostFacadeAndRoundTrip(t *testing.T) {
	srv, log := newTMDBTestServer(t)

	var cfgMu sync.Mutex
	cfg := json.RawMessage(`{"token":"tok-1","api_key":""}`)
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
		Args:           []string{"plugin", "tmdb"},
		Env:            helperEnvSlice(srv.URL),
		Config:         getConfig,
		RestartBackoff: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("pluginhost.Open: %v", err)
	}
	t.Cleanup(func() { _ = host.Close() })

	if host.Nome() != "tmdb" {
		t.Fatalf("Nome() = %q, want tmdb", host.Nome())
	}
	info := host.Info()
	if info.Name != "tmdb" || info.Protocol != pluginwire.ProtocolVersion {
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

	p := provider.Provider(host)

	results, err := p.Buscar(ctx, "Matrix", "movie", "en")
	if err != nil {
		t.Fatalf("Buscar: %v", err)
	}
	if len(results) != 1 || results[0].Source != "tmdb" || results[0].SourceID != "603" || results[0].Title != "The Matrix" {
		t.Fatalf("Buscar results = %+v", results)
	}
	if got := log.last().auth; got != "Bearer tok-1" {
		t.Errorf("first request Authorization = %q, want Bearer tok-1", got)
	}

	// Live credential (ADR-0056): changing the supplier pushes configure to the
	// running child and the next request uses the new token.
	setConfig(`{"token":"tok-2","api_key":""}`)
	if _, err := p.Buscar(ctx, "Matrix", "movie", "en"); err != nil {
		t.Fatalf("Buscar after config change: %v", err)
	}
	if got := log.last().auth; got != "Bearer tok-2" {
		t.Errorf("request after config change Authorization = %q, want Bearer tok-2", got)
	}

	raw, err := p.BuscarDetalhe(ctx, "603", "movie", nil)
	if err != nil {
		t.Fatalf("BuscarDetalhe: %v", err)
	}
	mapped, err := p.MapearDetalhe(raw)
	if err != nil {
		t.Fatalf("MapearDetalhe: %v", err)
	}
	mappedJSON, err := json.Marshal(mapped)
	if err != nil {
		t.Fatalf("marshal mapped: %v", err)
	}
	if !strings.Contains(string(mappedJSON), "The Matrix") || !strings.Contains(string(mappedJSON), "1999-03-31") {
		t.Errorf("mapped detail = %s", mappedJSON)
	}

	sims, err := host.(provider.SimilarProvider).Similares(raw)
	if err != nil {
		t.Fatalf("Similares: %v", err)
	}
	if len(sims) != 1 || sims[0].SourceID != "604" || sims[0].Title != "The Matrix Reloaded" {
		t.Errorf("Similares = %+v", sims)
	}
	if id, ok := host.(provider.TvdbCruzadoProvider).TvdbIDDoDetalheSerie(raw); !ok || id != "81189" {
		t.Errorf("TvdbIDDoDetalheSerie = %q, %v", id, ok)
	}

	col, err := host.(provider.ColecaoProvider).BuscarColecao(ctx, "2344", "pt-BR")
	if err != nil {
		t.Fatalf("BuscarColecao: %v", err)
	}
	if col.Name != "Colecao Matrix" || len(col.Parts) != 2 {
		t.Errorf("BuscarColecao = %+v", col)
	}

	rich, ok, err := host.(provider.SerieRicoProvider).BuscarSerieDetalheRico(ctx, "81189", nil)
	if err != nil || !ok || rich["airing_status"] != "Ended" {
		t.Errorf("BuscarSerieDetalheRico = %v, %v, %v", rich, ok, err)
	}

	if _, err := p.BuscarDetalhe(ctx, "404", "movie", nil); !errors.Is(err, provider.ErrNaoEncontrado) {
		t.Errorf("404 error = %v, want provider.ErrNaoEncontrado through the host", err)
	}

	_, err = p.BuscarDetalhe(ctx, "777", "movie", nil)
	var providerErr *pluginhost.ProviderError
	if !errors.As(err, &providerErr) {
		t.Fatalf("500 error = %v (%T), want *pluginhost.ProviderError", err, err)
	}
	if providerErr.Code != "tmdb_error" {
		t.Errorf("500 ProviderError code = %q, want tmdb_error", providerErr.Code)
	}
}

func TestHostOpenRejectsConfigMissingCredential(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err = pluginhost.Open(ctx, pluginhost.Options{
		Path:           exe,
		Args:           []string{"plugin", "tmdb"},
		Env:            helperEnvSlice("http://127.0.0.1:1"),
		Config:         func() json.RawMessage { return json.RawMessage(`{}`) },
		RestartBackoff: 10 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("Open succeeded with a config that omits the credential fields")
	}
	var providerErr *pluginhost.ProviderError
	if !errors.As(err, &providerErr) {
		t.Fatalf("Open error = %v (%T), want *pluginhost.ProviderError", err, err)
	}
	if providerErr.Code != "config_error" {
		t.Errorf("Open error code = %q, want config_error", providerErr.Code)
	}
}
