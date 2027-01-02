package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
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

	t.Run("keeps canonical priority with plugin-only bundled providers", func(t *testing.T) {
		fanartPlugin := &pluginHostStub{stubProvider: stubProvider{name: "fanarttv"}}
		got := mergeProviders([]provider.Provider{baseTvdb, baseMusic}, []provider.Provider{pluginTmdb, fanartPlugin, extAlpha})
		want := []provider.Provider{pluginTmdb, baseTvdb, fanartPlugin, baseMusic, extAlpha}
		if len(got) != len(want) {
			t.Fatalf("len(mergeProviders) = %d, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("mergeProviders[%d] = %v, want %v", i, got[i], want[i])
			}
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

func setMontarTestEnv(t *testing.T) string {
	t.Helper()
	t.Setenv("MYMEDIADB_FAKE_PROVIDER", "")
	base := t.TempDir()
	t.Setenv("MYMEDIADB_ASSETS_DIR", filepath.Join(base, "assets"))
	t.Setenv("MYMEDIADB_BACKUP_DIR", filepath.Join(base, "backups"))
	t.Setenv("MYMEDIADB_YTDLP_DIR", filepath.Join(base, "bin"))
	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	t.Setenv("MYMEDIADB_PLUGINS_DIR", pluginsDir)
	return pluginsDir
}

// TestMontarOpcoesServerWiresPluginManagerAndLegacyIntegrations proves the
// integration (ADR-0062/ADR-0063): the plugin manager is injected into the
// server, GET /plugins lists both bundled plugins with their config fields and
// GET /api/v1/integrations only lists the remaining legacy providers.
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
			ID      string `json:"id"`
			Builtin bool   `json:"builtin"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode plugins list: %v (body=%s)", err, rec.Body.String())
	}
	if list.PluginsDir != pluginsDir {
		t.Errorf("plugins_dir = %q, want %q", list.PluginsDir, pluginsDir)
	}
	builtinIDs := map[string]bool{}
	for _, plugin := range list.Plugins {
		if plugin.Builtin {
			builtinIDs[plugin.ID] = true
		}
	}
	for _, want := range []string{"tmdb", "fanarttv"} {
		if !builtinIDs[want] {
			t.Errorf("GET /api/v1/plugins did not list built-in %q: %s", want, rec.Body.String())
		}
	}

	for id, fields := range map[string][]string{
		"tmdb":     {"token", "api_key"},
		"fanarttv": {"api_key", "tipos"},
	} {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/plugins/"+id, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/plugins/%s status = %d, want 200 (body=%s)", id, rec.Code, rec.Body.String())
		}
		var detail struct {
			ConfigFields []struct {
				Name string `json:"name"`
			} `json:"config_fields"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
			t.Fatalf("decode %s plugin detail: %v (body=%s)", id, err, rec.Body.String())
		}
		fieldNames := map[string]bool{}
		for _, field := range detail.ConfigFields {
			fieldNames[field.Name] = true
		}
		for _, want := range fields {
			if !fieldNames[want] {
				t.Errorf("GET /api/v1/plugins/%s config_fields missing %q: %s", id, want, rec.Body.String())
			}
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
	for _, migrated := range []string{"tmdb", "fanarttv"} {
		if slugs[migrated] {
			t.Errorf("GET /api/v1/integrations still lists plugin-backed %q: %s", migrated, rec.Body.String())
		}
	}
	for _, want := range []string{"tvdb", "acoustid"} {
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

func TestMergeProvidersImvdbPrecedeMusicBrainz(t *testing.T) {
	mb := &stubProvider{name: "musicbrainz"}
	imvdb := &stubProvider{name: "imvdb"}
	got := mergeProviders([]provider.Provider{mb}, []provider.Provider{imvdb})
	if len(got) != 2 || got[0].Nome() != "imvdb" || got[1].Nome() != "musicbrainz" {
		t.Fatalf("ordem = %v, want [imvdb musicbrainz]", []string{got[0].Nome(), got[1].Nome()})
	}
}
