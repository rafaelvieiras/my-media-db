package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/integration"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdb"
)

type stubProvider struct {
	closed    int
	closeErr  error
	name      string
	mapCalls  int
	mapResult map[string]any
}

func (s *stubProvider) Nome() string {
	if s.name != "" {
		return s.name
	}
	return "tmdb"
}
func (*stubProvider) Buscar(context.Context, string, string, string) ([]provider.ResultadoExterno, error) {
	return nil, nil
}
func (*stubProvider) BuscarDetalhe(context.Context, string, string, []string) (json.RawMessage, error) {
	return nil, nil
}
func (s *stubProvider) MapearDetalhe(json.RawMessage) (map[string]any, error) {
	s.mapCalls++
	if s.mapResult != nil {
		return s.mapResult, nil
	}
	return nil, nil
}
func (s *stubProvider) Close() error {
	s.closed++
	return s.closeErr
}

func TestParseSubcommand(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    string
		wantErr bool
	}{
		{"no args", nil, "", false},
		{"server args ignored", []string{"--port", "8080"}, "", false},
		{"plugin tmdb", []string{"plugin", "tmdb"}, "tmdb", false},
		{"plugin missing name", []string{"plugin"}, "", true},
		{"unknown plugin", []string{"plugin", "tvdb"}, "", true},
		{"extra args", []string{"plugin", "tmdb", "extra"}, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseSubcommand(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseSubcommand(%v) error = nil, want error", tc.args)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseSubcommand(%v): %v", tc.args, err)
			}
			if got != tc.want {
				t.Errorf("parseSubcommand(%v) = %q, want %q", tc.args, got, tc.want)
			}
		})
	}
}

func TestTMDBPluginEnabled(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"1", true},
		{"0", false},
		{"", false},
		{"true", false},
	} {
		t.Setenv("MYMEDIADB_TMDB_PLUGIN", tc.value)
		if got := tmdbPluginEnabled(); got != tc.want {
			t.Errorf("tmdbPluginEnabled() with %q = %v, want %v", tc.value, got, tc.want)
		}
	}
}

func TestMinimalPluginEnvDoesNotLeakHostEnvironment(t *testing.T) {
	t.Setenv("MYMEDIADB_TMDB_TOKEN", "super-secret")
	t.Setenv("MYMEDIADB_DB_PATH", "/tmp/secret.sqlite")

	env := minimalPluginEnv()
	if env == nil {
		t.Fatal("minimalPluginEnv() returned nil; plugin.Client would inherit all of os.Environ()")
	}
	for _, entry := range env {
		if strings.Contains(entry, "super-secret") || strings.HasPrefix(entry, "MYMEDIADB_") {
			t.Errorf("minimalPluginEnv leaked host entry %q", entry)
		}
	}
	if value, ok := os.LookupEnv("PATH"); ok {
		want := "PATH=" + value
		found := false
		for _, entry := range env {
			if entry == want {
				found = true
			}
		}
		if !found {
			t.Errorf("minimalPluginEnv() missing %q", want)
		}
	}
}

func TestMinimalPluginEnvPassesProxyAndTLS(t *testing.T) {
	want := map[string]string{
		"HTTPS_PROXY":   "http://proxy.internal:3128",
		"HTTP_PROXY":    "http://proxy.internal:3128",
		"NO_PROXY":      "localhost,127.0.0.1,.internal",
		"ALL_PROXY":     "socks5://proxy.internal:1080",
		"https_proxy":   "http://lower.internal:3128",
		"http_proxy":    "http://lower.internal:3128",
		"no_proxy":      "localhost,.lower",
		"all_proxy":     "socks5://lower.internal:1080",
		"SSL_CERT_FILE": "/etc/ssl/custom/ca.pem",
		"SSL_CERT_DIR":  "/etc/ssl/custom/certs",
	}
	for key, value := range want {
		t.Setenv(key, value)
	}
	t.Setenv("MYMEDIADB_TMDB_TOKEN", "secret-token")
	t.Setenv("MYMEDIADB_TMDB_API_KEY", "secret-api-key")

	env := minimalPluginEnv()
	got := map[string]string{}
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("malformed env entry %q", entry)
		}
		if strings.HasPrefix(key, "MYMEDIADB_") {
			t.Errorf("minimalPluginEnv leaked host entry %q", entry)
		}
		if strings.Contains(value, "secret-token") || strings.Contains(value, "secret-api-key") {
			t.Errorf("minimalPluginEnv leaked secret in %q", entry)
		}
		got[key] = value
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("minimalPluginEnv()[%q] = %q, want %q", key, got[key], value)
		}
	}
}

func TestTMDBProviderForSelectsMode(t *testing.T) {
	database := setupBancoTeste(t)
	ctx := context.Background()
	writeConfig := func(values string) {
		t.Helper()
		if _, err := sqlcgen.New(database.Write).UpsertIntegrationConfig(ctx, sqlcgen.UpsertIntegrationConfigParams{
			Slug:       "tmdb",
			ValuesJson: values,
		}); err != nil {
			t.Fatalf("UpsertIntegrationConfig: %v", err)
		}
	}
	writeConfig(`{"token":"do-banco"}`)
	resolver := integration.NovoResolver(database)

	t.Run("default keeps in-process client", func(t *testing.T) {
		opened := false
		open := func(context.Context, func() json.RawMessage) (pluginProvider, error) {
			opened = true
			return &stubProvider{}, nil
		}
		p, closer, err := tmdbProviderFor(ctx, resolver, false, open)
		if err != nil {
			t.Fatalf("tmdbProviderFor: %v", err)
		}
		if opened {
			t.Error("plugin opener called in default mode")
		}
		if closer != nil {
			t.Errorf("default mode returned a closer (%T), want nil", closer)
		}
		if _, ok := p.(*tmdb.Client); !ok {
			t.Errorf("default provider type = %T, want *tmdb.Client", p)
		}
		if _, ok := p.(pluginhost.Host); ok {
			t.Error("default provider must not be a plugin host")
		}
		if p.Nome() != "tmdb" {
			t.Errorf("Nome() = %q, want tmdb", p.Nome())
		}
	})

	t.Run("flag selects plugin host with live config supplier", func(t *testing.T) {
		opened := false
		var captured func() json.RawMessage
		stub := &stubProvider{}
		open := func(_ context.Context, cfg func() json.RawMessage) (pluginProvider, error) {
			opened = true
			captured = cfg
			return stub, nil
		}
		p, closer, err := tmdbProviderFor(ctx, resolver, true, open)
		if err != nil {
			t.Fatalf("tmdbProviderFor: %v", err)
		}
		if !opened || captured == nil {
			t.Fatal("plugin opener/config supplier not used in plugin mode")
		}
		if p.Nome() != "tmdb" {
			t.Errorf("Nome() = %q, want tmdb", p.Nome())
		}
		if closer != stub {
			t.Fatalf("closer = %v, want the opened plugin host", closer)
		}
		closeProviderCloser(closer)
		if stub.closed != 1 {
			t.Errorf("plugin Close calls = %d, want 1", stub.closed)
		}

		var first map[string]any
		if err := json.Unmarshal(captured(), &first); err != nil {
			t.Fatalf("config is not JSON: %v", err)
		}
		if first["token"] != "do-banco" {
			t.Errorf("config token = %v, want do-banco", first["token"])
		}
		if _, ok := first["api_key"]; !ok {
			t.Errorf("config missing api_key key: %v", first)
		}

		// A credential saved in the screen is resolved on the next call, not
		// frozen at boot (ADR-0056).
		writeConfig(`{"token":"salvo-depois"}`)
		var second map[string]any
		if err := json.Unmarshal(captured(), &second); err != nil {
			t.Fatalf("second config is not JSON: %v", err)
		}
		if second["token"] != "salvo-depois" {
			t.Errorf("live config token = %v, want salvo-depois", second["token"])
		}
	})
}

func TestTMDBPluginHostOptions(t *testing.T) {
	cfg := tmdbPluginConfig(func() tmdb.Credencial {
		return tmdb.Credencial{Token: "tok", APIKey: "key"}
	})
	env := []string{"PATH=/usr/bin"}
	opts := tmdbPluginHostOptions("/usr/local/bin/mymediadb", env, cfg)

	if opts.Path != "/usr/local/bin/mymediadb" {
		t.Errorf("Path = %q", opts.Path)
	}
	if !reflect.DeepEqual(opts.Args, []string{"plugin", "tmdb"}) {
		t.Errorf("Args = %v, want [plugin tmdb]", opts.Args)
	}
	if !reflect.DeepEqual(opts.Env, env) {
		t.Errorf("Env = %v, want %v", opts.Env, env)
	}
	if opts.CallTimeout != tmdbPluginCallTimeout || opts.CallTimeout <= 0 || opts.CallTimeout > 15*time.Second {
		t.Errorf("CallTimeout = %v, want %v", opts.CallTimeout, tmdbPluginCallTimeout)
	}
	if opts.Config == nil {
		t.Fatal("Config supplier is nil")
	}
	raw := opts.Config()
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("config is not JSON: %v (%s)", err, raw)
	}
	if parsed["token"] != "tok" || parsed["api_key"] != "key" {
		t.Errorf("config = %v, want token/key", parsed)
	}
}

func TestTMDBProviderForReturnsNoCloserOnOpenError(t *testing.T) {
	database := setupBancoTeste(t)
	resolver := integration.NovoResolver(database)
	openErr := errors.New("start tmdb plugin: boom")
	open := func(context.Context, func() json.RawMessage) (pluginProvider, error) {
		return nil, openErr
	}
	p, closer, err := tmdbProviderFor(context.Background(), resolver, true, open)
	if !errors.Is(err, openErr) {
		t.Fatalf("err = %v, want %v", err, openErr)
	}
	if p != nil || closer != nil {
		t.Errorf("on open error got provider=%v closer=%v, want nil/nil", p, closer)
	}
}

func TestCloseProviderCloser(t *testing.T) {
	closeProviderCloser(nil) // no-op, must not panic

	stub := &stubProvider{closeErr: errors.New("close failed")}
	closeProviderCloser(stub)
	if stub.closed != 1 {
		t.Errorf("Close calls = %d, want 1", stub.closed)
	}
}

func TestOpcoesServerOwnsAndClosesPluginCloser(t *testing.T) {
	t.Setenv("MYMEDIADB_FAKE_PROVIDER", "")
	t.Setenv("MYMEDIADB_TMDB_PLUGIN", "")

	builder := func(stub *stubProvider) provedoresBuilder {
		return func(context.Context, *integration.Resolver) ([]provider.Provider, providerCloser, error) {
			return []provider.Provider{stub}, stub, nil
		}
	}

	t.Run("success hands the closer to the caller", func(t *testing.T) {
		database := setupBancoTeste(t)
		base := t.TempDir()
		t.Setenv("MYMEDIADB_ASSETS_DIR", filepath.Join(base, "assets"))
		t.Setenv("MYMEDIADB_BACKUP_DIR", filepath.Join(base, "backups"))
		t.Setenv("MYMEDIADB_YTDLP_DIR", filepath.Join(base, "bin"))
		stub := &stubProvider{}

		opts, closer, err := montarOpcoesServer(database, builder(stub))
		if err != nil {
			t.Fatalf("montarOpcoesServer: %v", err)
		}
		if len(opts) == 0 {
			t.Error("montarOpcoesServer returned no server options")
		}
		if closer != stub {
			t.Fatalf("closer = %v, want the plugin host", closer)
		}
		if stub.closed != 0 {
			t.Errorf("plugin closed before shutdown: calls = %d", stub.closed)
		}
		closeProviderCloser(closer)
		if stub.closed != 1 {
			t.Errorf("plugin Close calls = %d, want 1", stub.closed)
		}
	})

	t.Run("boot failure after creation closes the plugin", func(t *testing.T) {
		database := setupBancoTeste(t)
		blocker := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatalf("write blocker file: %v", err)
		}
		t.Setenv("MYMEDIADB_ASSETS_DIR", filepath.Join(blocker, "assets"))
		stub := &stubProvider{}

		_, closer, err := montarOpcoesServer(database, builder(stub))
		if err == nil {
			t.Fatal("montarOpcoesServer succeeded with an invalid assets dir, want error")
		}
		if closer != nil {
			t.Errorf("closer = %v, want nil on boot error", closer)
		}
		if stub.closed != 1 {
			t.Errorf("plugin Close calls after boot error = %d, want 1", stub.closed)
		}
	})
}
