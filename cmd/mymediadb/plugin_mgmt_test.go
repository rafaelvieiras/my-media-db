package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/integration"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdb"
	"github.com/rafaelvieiras/my-media-db/internal/server"
)

func TestResolvePluginsDir(t *testing.T) {
	t.Run("env override is normalized to absolute and created", func(t *testing.T) {
		t.Chdir(t.TempDir())
		t.Setenv("MYMEDIADB_PLUGINS_DIR", filepath.Join("data", "..", "custom-plugins"))

		got, err := resolvePluginsDir()
		if err != nil {
			t.Fatalf("resolvePluginsDir: %v", err)
		}
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd: %v", err)
		}
		want := filepath.Join(cwd, "custom-plugins")
		if got != want {
			t.Errorf("resolvePluginsDir() = %q, want %q", got, want)
		}
		if !filepath.IsAbs(got) {
			t.Errorf("resolvePluginsDir() = %q, want an absolute path", got)
		}
		info, err := os.Stat(got)
		if err != nil {
			t.Fatalf("Stat(%q): %v", got, err)
		}
		if !info.IsDir() {
			t.Errorf("%q is not a directory", got)
		}
	})

	t.Run("default is plugins next to the database", func(t *testing.T) {
		t.Chdir(t.TempDir())
		t.Setenv("MYMEDIADB_PLUGINS_DIR", "")
		t.Setenv("MYMEDIADB_DB_PATH", filepath.Join("data", "mymediadb.sqlite"))

		got, err := resolvePluginsDir()
		if err != nil {
			t.Fatalf("resolvePluginsDir: %v", err)
		}
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd: %v", err)
		}
		want := filepath.Join(cwd, "data", "plugins")
		if got != want {
			t.Errorf("resolvePluginsDir() = %q, want %q", got, want)
		}
		if info, err := os.Stat(got); err != nil || !info.IsDir() {
			t.Errorf("default plugins directory not created: err=%v info=%v", err, info)
		}
	})

	t.Run("creation error is reported", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatalf("write blocker: %v", err)
		}
		t.Setenv("MYMEDIADB_PLUGINS_DIR", filepath.Join(blocker, "plugins"))

		if _, err := resolvePluginsDir(); err == nil {
			t.Fatal("resolvePluginsDir succeeded under a file, want error")
		}
	})
}

func TestMergeProviders(t *testing.T) {
	baseTmdb := &stubProvider{}
	baseTvdb := &stubProvider{name: "tvdb"}
	baseFanart := &stubProvider{name: "fanarttv"}
	baseMusic := &stubProvider{name: "musicbrainz"}
	base := []provider.Provider{baseTmdb, baseTvdb, baseFanart, baseMusic}
	pluginTmdb := &pluginHostStub{}
	extZeta := &stubProvider{name: "zeta"}
	extAlpha := &stubProvider{name: "alpha"}

	t.Run("replaces same name in place and appends in plugin order", func(t *testing.T) {
		got := mergeProviders(base, []provider.Provider{pluginTmdb, extZeta, extAlpha})
		want := []provider.Provider{pluginTmdb, baseTvdb, baseFanart, baseMusic, extZeta, extAlpha}
		if len(got) != len(want) {
			t.Fatalf("len(mergeProviders) = %d, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("mergeProviders[%d] = %v (%T), want %v (%T)", i, got[i], got[i], want[i], want[i])
			}
		}
	})

	t.Run("keeps in-process tmdb fallback without plugin tmdb", func(t *testing.T) {
		got := mergeProviders(base, []provider.Provider{extAlpha})
		if len(got) != 5 {
			t.Fatalf("len(mergeProviders) = %d, want 5", len(got))
		}
		if got[0] != baseTmdb {
			t.Errorf("tmdb fallback = %v, want the in-process base provider", got[0])
		}
		if got[4] != extAlpha {
			t.Errorf("external provider = %v, want alpha", got[4])
		}
	})

	t.Run("plugin replaces any same-name base provider", func(t *testing.T) {
		replacementTvdb := &stubProvider{name: "tvdb"}
		got := mergeProviders(base, []provider.Provider{replacementTvdb})
		if len(got) != 4 {
			t.Fatalf("len(mergeProviders) = %d, want 4", len(got))
		}
		if got[1] != replacementTvdb {
			t.Errorf("tvdb = %v, want the plugin replacement in the base position", got[1])
		}
	})

	t.Run("plugin providers seed an empty base", func(t *testing.T) {
		got := mergeProviders(nil, []provider.Provider{extZeta, extAlpha})
		if len(got) != 2 || got[0] != extZeta || got[1] != extAlpha {
			t.Fatalf("mergeProviders(nil, ...) = %v, want [zeta alpha] in manager order", got)
		}
	})

	t.Run("nil providers are ignored", func(t *testing.T) {
		got := mergeProviders([]provider.Provider{nil, baseTmdb}, []provider.Provider{nil, nil})
		if len(got) != 1 || got[0] != baseTmdb {
			t.Fatalf("mergeProviders with nils = %v, want only the base tmdb", got)
		}
	})
}

func TestProvedoresReaisAlwaysBuildsInProcessTMDB(t *testing.T) {
	// The plugin branch moved to the plugin manager (ADR-0062): the env flag
	// must not make provedoresReais open a plugin child.
	t.Setenv("MYMEDIADB_TMDB_PLUGIN", "1")
	database := setupBancoTeste(t)

	provs, closer, err := provedoresReais(context.Background(), integration.NovoResolver(database))
	if err != nil {
		t.Fatalf("provedoresReais: %v", err)
	}
	if closer != nil {
		t.Errorf("provedoresReais closer = %v, want nil (no plugin child)", closer)
	}
	var tmdbProv provider.Provider
	for _, p := range provs {
		if p.Nome() == "tmdb" {
			tmdbProv = p
			break
		}
	}
	if tmdbProv == nil {
		t.Fatal("provedoresReais did not register tmdb")
	}
	if _, ok := tmdbProv.(*tmdb.Client); !ok {
		t.Errorf("tmdb provider type = %T, want *tmdb.Client", tmdbProv)
	}
	if _, ok := tmdbProv.(pluginhost.Host); ok {
		t.Error("provedoresReais must not return a plugin host")
	}
}

func setMontarTestEnv(t *testing.T) string {
	t.Helper()
	t.Setenv("MYMEDIADB_FAKE_PROVIDER", "")
	t.Setenv("MYMEDIADB_TMDB_PLUGIN", "")
	base := t.TempDir()
	t.Setenv("MYMEDIADB_ASSETS_DIR", filepath.Join(base, "assets"))
	t.Setenv("MYMEDIADB_BACKUP_DIR", filepath.Join(base, "backups"))
	t.Setenv("MYMEDIADB_YTDLP_DIR", filepath.Join(base, "bin"))
	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	t.Setenv("MYMEDIADB_PLUGINS_DIR", pluginsDir)
	return pluginsDir
}

// TestMontarOpcoesServerWiresPluginManagerAndLegacyIntegrations proves the
// integration: the plugin manager is injected into the server (GET /plugins
// works and reports the resolved plugins_dir, and GET /plugins/tmdb exposes the
// TMDB config fields moved out of the legacy integrations screen), while
// GET /api/v1/integrations no longer lists tmdb.
func TestMontarOpcoesServerWiresPluginManagerAndLegacyIntegrations(t *testing.T) {
	database := setupBancoTeste(t)
	pluginsDir := setMontarTestEnv(t)

	opts, closer, err := montarOpcoesServer(database, provedoresReais)
	if err != nil {
		t.Fatalf("montarOpcoesServer: %v", err)
	}
	t.Cleanup(func() { closeProviderCloser(closer) })
	handler, err := server.New("test", database, opts...).Handler()
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/plugins", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/plugins status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var list struct {
		PluginsDir string `json:"plugins_dir"`
		Plugins    []struct {
			ID string `json:"id"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode plugins list: %v (body=%s)", err, rec.Body.String())
	}
	if list.PluginsDir != pluginsDir {
		t.Errorf("plugins_dir = %q, want %q", list.PluginsDir, pluginsDir)
	}
	foundTmdb := false
	for _, plugin := range list.Plugins {
		if plugin.ID == "tmdb" {
			foundTmdb = true
			break
		}
	}
	if !foundTmdb {
		t.Errorf("GET /api/v1/plugins did not list the built-in tmdb plugin: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/plugins/tmdb", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/plugins/tmdb status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var detail struct {
		ConfigFields []struct {
			Name string `json:"name"`
		} `json:"config_fields"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode plugin detail: %v (body=%s)", err, rec.Body.String())
	}
	fieldNames := map[string]bool{}
	for _, field := range detail.ConfigFields {
		fieldNames[field.Name] = true
	}
	for _, want := range []string{"token", "api_key"} {
		if !fieldNames[want] {
			t.Errorf("GET /api/v1/plugins/tmdb config_fields missing %q: %s", want, rec.Body.String())
		}
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/integrations", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/integrations status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var integrations struct {
		Integrations []struct {
			Slug string `json:"slug"`
		} `json:"integrations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &integrations); err != nil {
		t.Fatalf("decode integrations list: %v (body=%s)", err, rec.Body.String())
	}
	slugs := map[string]bool{}
	for _, integration := range integrations.Integrations {
		slugs[integration.Slug] = true
	}
	if slugs["tmdb"] {
		t.Errorf("GET /api/v1/integrations still lists tmdb: %s", rec.Body.String())
	}
	for _, want := range []string{"tvdb", "fanarttv", "acoustid"} {
		if !slugs[want] {
			t.Errorf("GET /api/v1/integrations missing legacy integration %q: %s", want, rec.Body.String())
		}
	}
}

func TestSearchProvidersForFakeModeKeepsFakeOnly(t *testing.T) {
	fakeMovie := &stubProvider{} // Nome() = "tmdb"
	fakeMusic := &stubProvider{name: "musicbrainz"}
	search := searchOptions{providers: []provider.Provider{fakeMovie, fakeMusic}, fake: true}

	pluginTmdb := &pluginHostStub{}
	extProvider := &stubProvider{name: "acme"}
	got := searchProvidersFor(search, []provider.Provider{pluginTmdb, extProvider})
	if len(got) != 2 || got[0] != fakeMovie || got[1] != fakeMusic {
		t.Fatalf("fake mode search providers = %v, want the fake-only providers untouched", got)
	}
	for _, p := range got {
		if _, isPlugin := p.(pluginhost.Host); isPlugin {
			t.Errorf("fake mode search registry contains a plugin host: %T", p)
		}
		if p.Nome() == "acme" {
			t.Errorf("fake mode search registry contains external provider acme")
		}
	}

	// Outside fake mode the same manager providers are merged over the base list.
	search.fake = false
	merged := searchProvidersFor(search, []provider.Provider{pluginTmdb, extProvider})
	if len(merged) != 3 {
		t.Fatalf("merged providers len = %d, want 3 (tmdb plugin + fake music + acme)", len(merged))
	}
	if merged[0] != pluginTmdb {
		t.Errorf("merged[0] = %T, want the tmdb plugin host in place", merged[0])
	}
}

func TestMontarOpcoesServerFakeModeDoesNotAutoEnableLegacyTMDB(t *testing.T) {
	database := setupBancoTeste(t)
	setMontarTestEnv(t)
	t.Setenv("MYMEDIADB_FAKE_PROVIDER", "1")
	t.Setenv("MYMEDIADB_TMDB_PLUGIN", "1")

	opts, closer, err := montarOpcoesServer(database, provedoresReais)
	if err != nil {
		t.Fatalf("montarOpcoesServer: %v", err)
	}
	t.Cleanup(func() { closeProviderCloser(closer) })

	row, err := sqlcgen.New(database.Read).GetPlugin(context.Background(), "tmdb")
	if err != nil {
		t.Fatalf("GetPlugin tmdb: %v", err)
	}
	if row.Enabled != 0 {
		t.Errorf("fake mode enabled the legacy tmdb plugin seed: %+v", row)
	}
	if len(opts) == 0 {
		t.Error("montarOpcoesServer returned no server options in fake mode")
	}
}

func TestMontarOpcoesServerFakeModeStillWiresPluginManager(t *testing.T) {
	database := setupBancoTeste(t)
	pluginsDir := setMontarTestEnv(t)
	t.Setenv("MYMEDIADB_FAKE_PROVIDER", "1")

	opts, closer, err := montarOpcoesServer(database, provedoresReais)
	if err != nil {
		t.Fatalf("montarOpcoesServer: %v", err)
	}
	t.Cleanup(func() { closeProviderCloser(closer) })
	handler, err := server.New("test", database, opts...).Handler()
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/plugins", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/plugins status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), pluginsDir) {
		t.Errorf("plugins response does not contain plugins_dir %q: %s", pluginsDir, rec.Body.String())
	}
}
