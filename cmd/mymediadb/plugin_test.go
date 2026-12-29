package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/integration"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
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

func TestCloseProviderCloser(t *testing.T) {
	closeProviderCloser(nil) // no-op, must not panic

	stub := &stubProvider{closeErr: errors.New("close failed")}
	closeProviderCloser(stub)
	if stub.closed != 1 {
		t.Errorf("Close calls = %d, want 1", stub.closed)
	}
}

func TestCloserGroupClosesAllMembersOnce(t *testing.T) {
	first := &stubProvider{name: "first"}
	second := &stubProvider{name: "second", closeErr: errors.New("second failed")}
	group := &closerGroup{closers: []providerCloser{first, nil, second}}

	err := group.Close()
	if err == nil || !strings.Contains(err.Error(), "second failed") {
		t.Fatalf("first Close error = %v, want second failed", err)
	}
	if first.closed != 1 || second.closed != 1 {
		t.Fatalf("Close calls = %d/%d, want 1/1", first.closed, second.closed)
	}

	// Idempotent: a second Close neither re-closes the children nor loses the error.
	if err2 := group.Close(); err2 == nil || !strings.Contains(err2.Error(), "second failed") {
		t.Errorf("second Close error = %v, want second failed", err2)
	}
	if first.closed != 1 || second.closed != 1 {
		t.Errorf("Close calls after second close = %d/%d, want 1/1", first.closed, second.closed)
	}

	var nilGroup *closerGroup
	if err := nilGroup.Close(); err != nil {
		t.Errorf("nil closerGroup Close = %v, want nil", err)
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

	t.Run("success hands the combined closer to the caller", func(t *testing.T) {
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
		if closer == nil {
			t.Fatal("closer = nil, want a closer for the plugin manager and builder child")
		}
		if _, ok := closer.(*closerGroup); !ok {
			t.Errorf("closer type = %T, want *closerGroup", closer)
		}
		if stub.closed != 0 {
			t.Errorf("plugin closed before shutdown: calls = %d", stub.closed)
		}
		closeProviderCloser(closer)
		if stub.closed != 1 {
			t.Errorf("plugin Close calls = %d, want 1", stub.closed)
		}
		// Closing again is a no-op for the combined closer.
		closeProviderCloser(closer)
		if stub.closed != 1 {
			t.Errorf("plugin Close calls after second close = %d, want 1", stub.closed)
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
