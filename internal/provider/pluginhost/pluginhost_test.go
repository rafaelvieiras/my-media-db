package pluginhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

var fixtureBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "pluginhost-fixture-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "temp dir:", err)
		os.Exit(1)
	}
	fixtureBin = filepath.Join(dir, "fixture-plugin")
	cmd := exec.Command("go", "build", "-o", fixtureBin, "./testdata/plugin")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building fixture plugin: %v\n%s", err, out)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

var allCaps = []string{
	pluginwire.CapabilityCollection,
	pluginwire.CapabilityAlternativeTitles,
	pluginwire.CapabilitySeries,
	pluginwire.CapabilitySeriesRich,
	pluginwire.CapabilityTvdbCross,
	pluginwire.CapabilitySimilar,
	pluginwire.CapabilityPerson,
	pluginwire.CapabilityIDResolver,
	pluginwire.CapabilityArtwork,
	pluginwire.CapabilityLibraryType,
}

type fixtureConfig struct {
	caps   []string
	name   string
	env    []string
	config func() json.RawMessage
	modify func(*Options)
}

func fixtureOptions(cfg fixtureConfig) Options {
	env := append(os.Environ(),
		"FIXTURE_CAPS="+strings.Join(cfg.caps, ","),
	)
	if cfg.name != "" {
		env = append(env, "FIXTURE_NAME="+cfg.name)
	}
	if len(cfg.env) > 0 {
		env = append(env, cfg.env...)
	}
	opts := Options{
		Path:           fixtureBin,
		Env:            env,
		Config:         cfg.config,
		RestartBackoff: 10 * time.Millisecond,
	}
	if cfg.modify != nil {
		cfg.modify(&opts)
	}
	return opts
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func openHost(t *testing.T, cfg fixtureConfig) (Host, *lockedBuffer) {
	t.Helper()
	logs := &lockedBuffer{}
	modify := cfg.modify
	cfg.modify = func(o *Options) {
		o.Stderr = logs
		if modify != nil {
			modify(o)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h, err := Open(ctx, fixtureOptions(cfg))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h, logs
}

func poll(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func assertProviderError(t *testing.T, err error, code string) *ProviderError {
	t.Helper()
	var pe *ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v (%T), want *ProviderError", err, err)
	}
	if pe.Code != code {
		t.Errorf("ProviderError code = %q, want %q (message %q)", pe.Code, code, pe.Message)
	}
	return pe
}

func capabilityAsserts(p provider.Provider) map[string]bool {
	_, colecao := p.(provider.ColecaoProvider)
	_, alt := p.(provider.TituloAlternativoProvider)
	_, serie := p.(provider.SerieProvider)
	_, rico := p.(provider.SerieRicoProvider)
	_, cruz := p.(provider.TvdbCruzadoProvider)
	_, sim := p.(provider.SimilarProvider)
	_, pessoa := p.(provider.PessoaProvider)
	_, idref := p.(provider.ResolvedorDeID)
	_, artwork := p.(provider.ArteProvider)
	_, artworkActive := p.(provider.ArteProviderAtivo)
	_, artworkType := p.(provider.ArtworkTypeProvider)
	_, artworkAvailability := p.(provider.ArtworkAvailabilityProvider)
	_, libraryType := p.(librarytype.Provider)
	return map[string]bool{
		pluginwire.CapabilityCollection:        colecao,
		pluginwire.CapabilityAlternativeTitles: alt,
		pluginwire.CapabilitySeries:            serie,
		pluginwire.CapabilitySeriesRich:        rico,
		pluginwire.CapabilityTvdbCross:         cruz,
		pluginwire.CapabilitySimilar:           sim,
		pluginwire.CapabilityPerson:            pessoa,
		pluginwire.CapabilityIDResolver:        idref,
		pluginwire.CapabilityArtwork:           artwork && artworkActive && artworkType && artworkAvailability,
		pluginwire.CapabilityLibraryType:       libraryType,
	}
}

func TestCapabilitiesComposition(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		caps []string
	}{
		{"provider only", nil},
		{"all capabilities", allCaps},
		{"subset", []string{pluginwire.CapabilityCollection, pluginwire.CapabilitySeries, pluginwire.CapabilityIDResolver}},
		{"unknown ignored", []string{"future_capability", pluginwire.CapabilityPerson}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, _ := openHost(t, fixtureConfig{caps: tc.caps})
			p := h
			var _ provider.Provider = p
			if p.Nome() != "fixture" {
				t.Errorf("Nome() = %q, want fixture", p.Nome())
			}
			want := map[string]bool{}
			for _, c := range tc.caps {
				want[c] = true
			}
			got := capabilityAsserts(p)
			for name, ok := range got {
				wantOK := want[name]
				if ok != wantOK {
					t.Errorf("capability %s assertion = %v, want %v", name, ok, wantOK)
				}
			}
			// Advertised capabilities reported by the host match the known subset.
			var wantCaps []string
			for _, c := range allCaps {
				if want[c] {
					wantCaps = append(wantCaps, c)
				}
			}
			gotCaps := h.Capabilities()
			sort.Strings(gotCaps)
			sort.Strings(wantCaps)
			if len(gotCaps) != len(wantCaps) || (len(gotCaps) > 0 && !reflect.DeepEqual(gotCaps, wantCaps)) {
				t.Errorf("Capabilities() = %v, want %v", gotCaps, wantCaps)
			}
			info := h.Info()
			if info.Name != "fixture" || info.Version != "1" || info.Protocol != pluginwire.ProtocolVersion {
				t.Errorf("Info() = %+v", info)
			}
		})
	}
}

func TestLibraryTypeCapabilityRoundTrip(t *testing.T) {
	t.Parallel()
	h, _ := openHost(t, fixtureConfig{caps: []string{pluginwire.CapabilityLibraryType}})
	typePlugin, ok := h.(librarytype.Provider)
	if !ok {
		t.Fatal("host with library_type capability does not implement librarytype.Provider")
	}
	descriptor, err := typePlugin.Describe(context.Background())
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}
	if descriptor.Type != "music_video" || descriptor.ContentType != "music_video" || descriptor.EntityType != "music_video" {
		t.Errorf("descriptor = %+v", descriptor)
	}
	if descriptor.Name != "Music Videos" || descriptor.Namespace != "plugin.musicvideo@1" {
		t.Errorf("descriptor metadata = %+v", descriptor)
	}
	items, err := typePlugin.Classify(context.Background(), []librarytype.FileFact{{Path: "a/b.mp4", Dir: "a", Name: "b"}})
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if len(items) != 1 || items[0].Path != "a/b.mp4" || items[0].GroupKey != "a" || items[0].Title != "b" {
		t.Errorf("classify result = %+v", items)
	}
}

func TestEntityTypeCapabilityCrossesPluginBoundary(t *testing.T) {
	t.Parallel()
	h, _ := openHost(t, fixtureConfig{caps: []string{pluginwire.CapabilityEntityType}})
	et, ok := h.(provider.EntityTypeProvider)
	if !ok {
		t.Fatal("host does not implement provider.EntityTypeProvider")
	}
	if !et.SupportsEntityType("music_video") {
		t.Error("SupportsEntityType(music_video) = false, want true")
	}
	if et.SupportsEntityType("movie") {
		t.Error("SupportsEntityType(movie) = true, want false")
	}

	plain, _ := openHost(t, fixtureConfig{})
	pet, ok := plain.(provider.EntityTypeProvider)
	if !ok {
		t.Fatal("plain host does not implement provider.EntityTypeProvider")
	}
	if pet.SupportsEntityType("music_video") {
		t.Error("plain host without entity_type capability answered true")
	}
}

func TestAllFacadeMasks(t *testing.T) {
	t.Parallel()
	for mask := 0; mask < 1<<len(capabilityTable); mask++ {
		p := newFacade(uint16(mask), &controller{}, adaptersFor(&core{}))
		if p == nil {
			t.Fatalf("mask %d: nil provider", mask)
		}
		got := capabilityAsserts(p)
		for _, c := range capabilityTable {
			want := mask&(1<<c.bit) != 0
			if got[c.name] != want {
				t.Errorf("mask %d: capability %s assertion = %v, want %v", mask, c.name, got[c.name], want)
			}
		}
	}
}

func TestCoreProvider(t *testing.T) {
	t.Parallel()
	h, logs := openHost(t, fixtureConfig{caps: allCaps})
	p := h
	ctx := context.Background()

	results, err := p.Buscar(ctx, "Example", "movie", "en")
	if err != nil {
		t.Fatalf("Buscar: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
	r := results[0]
	if r.Source != "fixture" || r.SourceID != "none:1" || r.Type != "movie" || r.Title != "Example" ||
		r.TituloOriginal != "orig-Example" || r.Overview == nil || *r.Overview != "overview en" ||
		r.Year == nil || *r.Year != "2020" || r.PosterURL == nil || *r.PosterURL != "https://img.example/Example" {
		t.Errorf("unexpected result: %+v", r)
	}
	// Unchanged config must not push another configure request (count stays 1).
	again, err := p.Buscar(ctx, "Example", "movie", "en")
	if err != nil {
		t.Fatalf("second Buscar: %v", err)
	}
	if again[0].SourceID != "none:1" {
		t.Errorf("configure sent again without change: SourceID = %q", again[0].SourceID)
	}

	raw, err := p.BuscarDetalhe(ctx, "42", "movie", []string{"en", "pt-BR"})
	if err != nil {
		t.Fatalf("BuscarDetalhe: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("detail payload is not JSON: %v (%s)", err, raw)
	}
	if payload["source_id"] != "42" || payload["type"] != "movie" {
		t.Errorf("unexpected payload: %v", payload)
	}
	langs, _ := payload["langs"].([]any)
	if len(langs) != 2 || langs[0] != "en" || langs[1] != "pt-BR" {
		t.Errorf("payload langs = %v", payload["langs"])
	}

	mapped, err := p.MapearDetalhe(raw)
	if err != nil {
		t.Fatalf("MapearDetalhe: %v", err)
	}
	if mapped["source_id"] != "42" || mapped["title"] != "mapped-none" {
		t.Errorf("MapearDetalhe = %v", mapped)
	}

	// Not found maps to the provider sentinel.
	_, err = p.Buscar(ctx, "notfound", "", "")
	if !errors.Is(err, provider.ErrNaoEncontrado) {
		t.Errorf("search notfound err = %v, want ErrNaoEncontrado", err)
	}
	_, err = p.BuscarDetalhe(ctx, "404", "movie", nil)
	if !errors.Is(err, provider.ErrNaoEncontrado) {
		t.Errorf("detail not found err = %v, want ErrNaoEncontrado", err)
	}

	// Provider errors carry code and message.
	_, err = p.Buscar(ctx, "provider-error", "", "")
	pe := assertProviderError(t, err, "rate_limited")
	if pe.Message != "slow down" {
		t.Errorf("provider message = %q", pe.Message)
	}

	// Bad payloads surface as errors.
	if _, err := p.MapearDetalhe(json.RawMessage(`not-json`)); err == nil {
		t.Error("invalid raw payload should error")
	}
	if _, err := p.MapearDetalhe(json.RawMessage(`123`)); err == nil {
		t.Error("non-object payload should error")
	}

	// Cancellation with deadline surfaces promptly and sends cancel to the plugin.
	cctx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = p.Buscar(cctx, "hang", "", "")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("hang err = %v, want DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("cancellation took %v", elapsed)
	}
	poll(t, "plugin cancel notification", func() bool {
		return strings.Contains(logs.String(), "canceled")
	})
}

func TestOptionalCapabilities(t *testing.T) {
	t.Parallel()
	h, _ := openHost(t, fixtureConfig{caps: allCaps})
	p := h
	ctx := context.Background()

	col := p.(provider.ColecaoProvider)
	coll, err := col.BuscarColecao(ctx, "77", "en")
	if err != nil {
		t.Fatalf("BuscarColecao: %v", err)
	}
	if coll.Source != "fixture" || coll.SourceID != "77" || coll.Name != "Collection 77" ||
		coll.Overview == nil || *coll.Overview != "lang en" || len(coll.Parts) != 1 || coll.Parts[0].SourceID != "part-1" {
		t.Errorf("unexpected collection: %+v", coll)
	}
	if _, err := col.BuscarColecao(ctx, "404", "en"); !errors.Is(err, provider.ErrNaoEncontrado) {
		t.Errorf("collection not found err = %v", err)
	}

	alt := p.(provider.TituloAlternativoProvider)
	titles, err := alt.BuscarTitulosAlternativos(ctx, "movie", "42")
	if err != nil {
		t.Fatalf("BuscarTitulosAlternativos: %v", err)
	}
	if !reflect.DeepEqual(titles, []string{"42-alt", "movie-alt"}) {
		t.Errorf("titles = %v", titles)
	}

	serie := p.(provider.SerieProvider)
	tree, err := serie.BuscarSerieArvore(ctx, "42", []string{"en"})
	if err != nil {
		t.Fatalf("BuscarSerieArvore: %v", err)
	}
	if tree.DefaultSeasonType != "official" || len(tree.SeasonTypes) != 2 || len(tree.Temporadas) != 1 ||
		tree.Temporadas[0].SeasonNumber != 0 || len(tree.Temporadas[0].Episodios) != 1 ||
		tree.Temporadas[0].Episodios[0].Numbering["official"] != (provider.Numero{Season: 0, Number: 1}) ||
		len(tree.Groups) != 1 {
		t.Errorf("unexpected tree: %+v", tree)
	}
	if _, err := serie.BuscarSerieArvore(ctx, "404", nil); !errors.Is(err, provider.ErrNaoEncontrado) {
		t.Errorf("series not found err = %v", err)
	}

	rico := p.(provider.SerieRicoProvider)
	canonical, ok, err := rico.BuscarSerieDetalheRico(ctx, "42", []string{"en"})
	if err != nil || !ok || canonical["tagline"] != "rich-42" {
		t.Errorf("BuscarSerieDetalheRico = %v %v %v", canonical, ok, err)
	}
	if canonical, ok, err := rico.BuscarSerieDetalheRico(ctx, "none", nil); err != nil || ok || len(canonical) != 0 {
		t.Errorf("rich miss = %v %v %v, want empty false nil", canonical, ok, err)
	}

	cruz := p.(provider.TvdbCruzadoProvider)
	if id, ok := cruz.TvdbIDDoDetalheSerie(json.RawMessage(`{"tvdb_id":"555"}`)); id != "555" || !ok {
		t.Errorf("TvdbIDDoDetalheSerie = %q %v", id, ok)
	}
	if id, ok := cruz.TvdbIDDoDetalheSerie(json.RawMessage(`{"other":1}`)); id != "" || ok {
		t.Errorf("TvdbIDDoDetalheSerie miss = %q %v", id, ok)
	}

	sim := p.(provider.SimilarProvider)
	similars, err := sim.Similares(json.RawMessage(`{"source_id":"42"}`))
	if err != nil {
		t.Fatalf("Similares: %v", err)
	}
	if len(similars) != 1 || similars[0].SourceID != "sim-1" || similars[0].Title != "Similar" ||
		similars[0].Year == nil || *similars[0].Year != "2018" {
		t.Errorf("similars = %+v", similars)
	}
	if _, err := sim.Similares(json.RawMessage(`[]`)); err == nil {
		t.Error("bad similar payload should error")
	}

	pessoa := p.(provider.PessoaProvider)
	credits, err := pessoa.BuscarFilmografia(ctx, "person-1", "en")
	if err != nil {
		t.Fatalf("BuscarFilmografia: %v", err)
	}
	if len(credits) != 1 || credits[0].SourceID != "work-1" || credits[0].Title != "Work person-1" ||
		credits[0].Kind != "cast" || credits[0].Character == nil || *credits[0].Character != "Role" {
		t.Errorf("credits = %+v", credits)
	}
	if _, err := pessoa.BuscarFilmografia(ctx, "404", "en"); !errors.Is(err, provider.ErrNaoEncontrado) {
		t.Errorf("person not found err = %v", err)
	}

	arte := p.(provider.ArteProvider)
	artworks, err := arte.BuscarArtes(ctx, provider.ExternalIDs{Tmdb: "603", Imdb: "tt0133093", Tvdb: "81189", Mbid: "mbid-1"}, "movie", []string{"pt-BR", "en"})
	if err != nil {
		t.Fatalf("BuscarArtes: %v", err)
	}
	if len(artworks) != 2 {
		t.Fatalf("artworks = %+v, want 2", artworks)
	}
	if artworks[0].Kind != "poster" || artworks[0].Lang != "pt-BR" || artworks[0].Likes != 10 ||
		!strings.Contains(artworks[0].URL, "/movie/603:tt0133093:81189:mbid-1") {
		t.Errorf("first artwork = %+v", artworks[0])
	}
	if artworks[1].Kind != "disc" || artworks[1].DiscType != "bluray" || artworks[1].Disc != 1 || artworks[1].Season != "all" {
		t.Errorf("second artwork = %+v", artworks[1])
	}

	resolver := p.(provider.ResolvedorDeID)
	resolved, err := resolver.ResolverID(ctx, provider.ReferenciaDeID{Fonte: "imdb", ID: "tt1234567", Tipo: "movie"}, "en")
	if err != nil {
		t.Fatalf("ResolverID: %v", err)
	}
	if len(resolved) != 1 || resolved[0].Source != "imdb" || resolved[0].SourceID != "tt1234567" ||
		resolved[0].Type != "movie" || resolved[0].Title != "Resolved tt1234567" {
		t.Errorf("resolved = %+v", resolved)
	}
}

func TestArtworkCapabilityAndAvailability(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	current := `{}`
	supplier := func() json.RawMessage {
		mu.Lock()
		defer mu.Unlock()
		return json.RawMessage(current)
	}
	set := func(raw string) {
		mu.Lock()
		current = raw
		mu.Unlock()
	}
	h, _ := openHost(t, fixtureConfig{caps: []string{pluginwire.CapabilityArtwork}, config: supplier})
	art := h.(provider.ArteProvider)
	active := h.(provider.ArteProviderAtivo)
	typeCap := h.(provider.ArtworkTypeProvider)
	availability := h.(provider.ArtworkAvailabilityProvider)
	if typeCap.SupportsArtworkType("movie") || availability.ArtworkAvailableForType("movie") {
		t.Error("type-aware availability must be false without a configured token")
	}
	if _, ok := h.(provider.ColecaoProvider); ok {
		t.Error("artwork-only host should not implement collection capability")
	}

	ctx := context.Background()
	artworks, err := art.BuscarArtes(ctx, provider.ExternalIDs{Tvdb: "71663"}, "tv", nil)
	if err != nil {
		t.Fatalf("BuscarArtes: %v", err)
	}
	if len(artworks) != 2 || !strings.Contains(artworks[0].URL, "/tv/::71663:") {
		t.Errorf("artworks = %+v", artworks)
	}
	if active.ArtesDisponiveis() {
		t.Error("ArtesDisponiveis() = true without a configured token")
	}

	// The generic fixture ignores the optional type filter: once live it is
	// available for any requested type (existing generic plugin behavior).
	set(`{"token":"live"}`)
	if !active.ArtesDisponiveis() {
		t.Error("ArtesDisponiveis() = false after live configuration")
	}
	if !typeCap.SupportsArtworkType("movie") || !typeCap.SupportsArtworkType("any-custom-type") {
		t.Error("generic fixture should report every type available once live")
	}

	// The optional fixture types list restricts type-aware availability.
	set(`{"token":"live","types":"movie"}`)
	if !typeCap.SupportsArtworkType("movie") || typeCap.SupportsArtworkType("tv") {
		t.Error("pluginhost artwork adapter must honor the plugin's configured types")
	}
	if availability.ArtworkAvailableForType("movie") != true || availability.ArtworkAvailableForType("tv") != false {
		t.Error("ArtworkAvailableForType must honor the configured types")
	}
	if !active.ArtesDisponiveis() {
		t.Error("generic ArtesDisponiveis() should stay true while the token is live")
	}

	set(`{"token":"err"}`)
	if active.ArtesDisponiveis() {
		t.Error("ArtesDisponiveis() = true when artwork_available fails")
	}
	if typeCap.SupportsArtworkType("movie") {
		t.Error("type-aware availability must be false when artwork_available fails")
	}
}

func TestConfigureAppliedOnChange(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	current := `{"token":"one"}`
	supplier := func() json.RawMessage {
		mu.Lock()
		defer mu.Unlock()
		return json.RawMessage(current)
	}
	set := func(raw string) {
		mu.Lock()
		current = raw
		mu.Unlock()
	}
	h, _ := openHost(t, fixtureConfig{caps: allCaps, config: supplier})
	p := h
	ctx := context.Background()

	sourceID := func(query string) (string, error) {
		res, err := p.Buscar(ctx, query, "movie", "en")
		if err != nil {
			return "", err
		}
		return res[0].SourceID, nil
	}
	got, err := sourceID("q")
	if err != nil || got != "one:1" {
		t.Fatalf("initial = %q, %v; want one:1", got, err)
	}
	if got, err = sourceID("q"); err != nil || got != "one:1" {
		t.Fatalf("unchanged = %q, %v; want one:1", got, err)
	}

	set(`{"token":"two"}`)
	if got, err = sourceID("q"); err != nil || got != "two:2" {
		t.Fatalf("after change = %q, %v; want two:2", got, err)
	}
	if got, err = sourceID("q"); err != nil || got != "two:2" {
		t.Fatalf("steady after change = %q, %v; want two:2", got, err)
	}

	set(`{"reject":true}`)
	_, err = sourceID("q")
	_ = assertProviderError(t, err, "config_error")

	set(`{"token":"three"}`)
	if got, err = sourceID("q"); err != nil || got != "three:3" {
		t.Fatalf("after recovery = %q, %v; want three:3", got, err)
	}

	set(`not-json`)
	_, err = sourceID("q")
	_ = assertProviderError(t, err, "plugin_error")
}

func TestConfigureRacesWithRestart(t *testing.T) {
	t.Parallel()
	waitFile := filepath.Join(t.TempDir(), "init-allow")
	if err := os.WriteFile(waitFile, []byte("go"), 0o600); err != nil {
		t.Fatalf("write wait file: %v", err)
	}
	var mu sync.Mutex
	current := `{"token":"one"}`
	calls := 0
	supplier := func() json.RawMessage {
		mu.Lock()
		raw := current
		calls++
		mu.Unlock()
		return json.RawMessage(raw)
	}
	set := func(raw string) {
		mu.Lock()
		current = raw
		mu.Unlock()
	}
	h, _ := openHost(t, fixtureConfig{
		caps:   allCaps,
		config: supplier,
		env:    []string{"FIXTURE_INIT_WAIT_FILE=" + waitFile},
	})
	p := h
	ctx := context.Background()
	res, err := p.Buscar(ctx, "q", "movie", "en")
	if err != nil || res[0].SourceID != "one:1" {
		t.Fatalf("initial = %+v, %v; want one:1", res, err)
	}
	if err := os.Remove(waitFile); err != nil {
		t.Fatalf("remove wait file: %v", err)
	}
	set(`{"token":"two"}`)

	restartDone := make(chan error, 1)
	go func() { restartDone <- h.Restart(ctx) }()
	// Wait until Restart has cleared the current session; it then blocks
	// spawning the fresh child on waitFile while still holding startMu.
	poll(t, "restart to clear session", func() bool {
		return h.Status().State != plugin.StateRunning
	})

	mu.Lock()
	baseline := calls
	mu.Unlock()
	type buscarResult struct {
		sourceID string
		err      error
	}
	aDone := make(chan buscarResult, 1)
	go func() {
		res, err := p.Buscar(ctx, "race", "movie", "en")
		if err != nil {
			aDone <- buscarResult{err: err}
			return
		}
		aDone <- buscarResult{sourceID: res[0].SourceID}
	}()
	// On the old code path the racing syncConfig snapshots twice before it
	// blocks on startMu; on the fixed path it blocks on startMu before reading
	// the supplier. Wait for the stale snapshot when it happens.
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := calls - baseline
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	set(`{"token":"three"}`)
	if err := os.WriteFile(waitFile, []byte("go"), 0o600); err != nil {
		t.Fatalf("recreate wait file: %v", err)
	}
	if err := <-restartDone; err != nil {
		t.Fatalf("Restart: %v", err)
	}
	ares := <-aDone
	if ares.err != nil {
		t.Fatalf("racing Buscar: %v", ares.err)
	}
	if !strings.HasPrefix(ares.sourceID, "three:") {
		t.Errorf("racing call observed stale config: %q, want three:*", ares.sourceID)
	}
	res, err = p.Buscar(ctx, "after", "movie", "en")
	if err != nil {
		t.Fatalf("Buscar after race: %v", err)
	}
	if !strings.HasPrefix(res[0].SourceID, "three:") {
		t.Errorf("child regressed to stale config: %q, want three:*", res[0].SourceID)
	}
}

func TestOpenErrors(t *testing.T) {
	t.Parallel()
	if _, err := Open(context.Background(), Options{}); err == nil {
		t.Error("missing Path should fail")
	}

	_, err := Open(context.Background(), fixtureOptions(fixtureConfig{
		caps:   allCaps,
		config: func() json.RawMessage { return json.RawMessage(`{"reject":true}`) },
	}))
	pe := assertProviderError(t, err, "config_error")
	if !strings.Contains(pe.Message, "rejected") {
		t.Errorf("message = %q", pe.Message)
	}

	_, err = Open(context.Background(), fixtureOptions(fixtureConfig{
		caps: allCaps,
		env:  []string{"FIXTURE_PROTOCOL=2"},
	}))
	_ = assertProviderError(t, err, "protocol_mismatch")

	_, err = Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "missing")})
	_ = assertProviderError(t, err, "plugin_transport")

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Open(canceled, fixtureOptions(fixtureConfig{caps: allCaps}))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Open with canceled ctx = %v, want context.Canceled", err)
	}
}

func TestCrashRestartAndStatus(t *testing.T) {
	t.Parallel()
	cfg := func() json.RawMessage { return json.RawMessage(`{"token":"tok"}`) }
	h, _ := openHost(t, fixtureConfig{caps: allCaps, config: cfg, modify: func(o *Options) {
		o.RestartBackoff = 30 * time.Millisecond
	}})
	p := h
	ctx := context.Background()

	res, err := p.Buscar(ctx, "ok", "movie", "en")
	if err != nil {
		t.Fatalf("Buscar: %v", err)
	}
	if res[0].SourceID != "tok:1" {
		t.Errorf("initial SourceID = %q", res[0].SourceID)
	}
	st := h.Status()
	if st.State != plugin.StateRunning || st.Restarts != 0 || st.StartedAt.IsZero() {
		t.Errorf("status = %+v", st)
	}

	_, err = p.Buscar(ctx, "crash", "movie", "en")
	_ = assertProviderError(t, err, "plugin_transport")
	st = h.Status()
	if st.State != plugin.StateStopped || st.LastError == "" {
		t.Errorf("status after crash = %+v", st)
	}

	poll(t, "plugin restart", func() bool {
		res, err := p.Buscar(ctx, "after", "movie", "en")
		return err == nil && len(res) == 1 && res[0].Title == "after"
	})
	if res, err := p.Buscar(ctx, "after", "movie", "en"); err != nil || res[0].SourceID != "tok:1" {
		t.Errorf("after restart = %+v, %v; want configure re-applied", res, err)
	}
	st = h.Status()
	if st.State != plugin.StateRunning || st.Restarts != 1 {
		t.Errorf("status after restart = %+v", st)
	}
}

func TestRestartAndClose(t *testing.T) {
	t.Parallel()
	h, _ := openHost(t, fixtureConfig{
		caps:   allCaps,
		config: func() json.RawMessage { return json.RawMessage(`{"token":"tok"}`) },
	})
	p := h
	ctx := context.Background()
	if res, err := p.Buscar(ctx, "q", "movie", "en"); err != nil || res[0].SourceID != "tok:1" {
		t.Fatalf("initial = %+v, %v", res, err)
	}
	if err := h.Restart(ctx); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	st := h.Status()
	if st.State != plugin.StateRunning || st.Restarts != 1 {
		t.Errorf("status after restart = %+v", st)
	}
	if res, err := p.Buscar(ctx, "q", "movie", "en"); err != nil || res[0].SourceID != "tok:1" {
		t.Errorf("after restart = %+v, %v; want fresh process reconfigured", res, err)
	}

	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if st := h.Status(); st.State != plugin.StateClosed {
		t.Errorf("status after close = %+v", st)
	}
	_, err := p.Buscar(ctx, "q", "movie", "en")
	_ = assertProviderError(t, err, "plugin_closed")
	if err := h.Restart(ctx); err == nil {
		t.Error("Restart after Close should fail")
	} else {
		_ = assertProviderError(t, err, "plugin_closed")
	}
}

func TestMapError(t *testing.T) {
	t.Parallel()
	if got := mapError(nil); got != nil {
		t.Errorf("mapError(nil) = %v", got)
	}
	if !errors.Is(mapError(context.DeadlineExceeded), context.DeadlineExceeded) {
		t.Error("deadline should pass through")
	}
	if !errors.Is(mapError(context.Canceled), context.Canceled) {
		t.Error("canceled should pass through")
	}
	if !errors.Is(mapError(&plugin.Error{Code: pluginwire.CodeNotFound}), provider.ErrNaoEncontrado) {
		t.Error("not found should map to provider.ErrNaoEncontrado")
	}
	bad := mapError(&plugin.Error{Code: pluginwire.CodeProviderError, Data: json.RawMessage(`{}`)})
	_ = assertProviderError(t, bad, "plugin_protocol")
	typed := mapError(&plugin.Error{Code: pluginwire.CodeProviderError, Data: json.RawMessage(`{"code":"quota","message":"full"}`)})
	pe := assertProviderError(t, typed, "quota")
	if pe.Message != "full" {
		t.Errorf("message = %q", pe.Message)
	}
	_ = assertProviderError(t, mapError(&plugin.Error{Code: pluginwire.CodeProtocolMismatch, Message: "x"}), "protocol_mismatch")
	_ = assertProviderError(t, mapError(&plugin.Error{Code: pluginwire.CodeConfigError, Message: "x"}), "config_error")
	_ = assertProviderError(t, mapError(&plugin.Error{Code: plugin.CodeInternalError, Message: "x"}), "plugin_error")
	_ = assertProviderError(t, mapError(&plugin.Error{Code: plugin.CodeMethodNotFound, Message: "x"}), "plugin_error")
	_ = assertProviderError(t, mapError(&plugin.Error{Code: plugin.CodeTransport, Message: "x"}), "plugin_transport")
	_ = assertProviderError(t, mapError(plugin.ErrClosed), "plugin_closed")
	_ = assertProviderError(t, mapError(errors.New("other")), "plugin_error")
}
