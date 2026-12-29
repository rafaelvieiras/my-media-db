package main

import (
	"context"
	"encoding/json"
	"os"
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

type stubProvider struct{}

func (stubProvider) Nome() string { return "tmdb" }
func (stubProvider) Buscar(context.Context, string, string, string) ([]provider.ResultadoExterno, error) {
	return nil, nil
}
func (stubProvider) BuscarDetalhe(context.Context, string, string, []string) (json.RawMessage, error) {
	return nil, nil
}
func (stubProvider) MapearDetalhe(json.RawMessage) (map[string]any, error) { return nil, nil }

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
		open := func(context.Context, func() json.RawMessage) (provider.Provider, error) {
			opened = true
			return stubProvider{}, nil
		}
		p, err := tmdbProviderFor(ctx, resolver, false, open)
		if err != nil {
			t.Fatalf("tmdbProviderFor: %v", err)
		}
		if opened {
			t.Error("plugin opener called in default mode")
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
		open := func(_ context.Context, cfg func() json.RawMessage) (provider.Provider, error) {
			opened = true
			captured = cfg
			return stubProvider{}, nil
		}
		p, err := tmdbProviderFor(ctx, resolver, true, open)
		if err != nil {
			t.Fatalf("tmdbProviderFor: %v", err)
		}
		if !opened || captured == nil {
			t.Fatal("plugin opener/config supplier not used in plugin mode")
		}
		if p.Nome() != "tmdb" {
			t.Errorf("Nome() = %q, want tmdb", p.Nome())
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
