package pluginmgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
)

func openTestDB(t *testing.T) *db.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plugins.sqlite")
	database, err := db.Open(db.Config{Path: path})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := database.Migrate(context.Background()); err != nil {
		_ = database.Close()
		t.Fatalf("db.Migrate: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

// newEmptyTestDB returns a migrated database without any plugin row so tests
// can observe the fresh builtin seeding (both enabled) or a clean table.
func newEmptyTestDB(t *testing.T) *db.DB {
	t.Helper()
	return openTestDB(t)
}

// newTestDB returns a migrated database with both built-in rows pre-seeded
// disabled, so tests that focus on external plugins or boot failure paths do
// not start the bundled children. Builtin seeding tests use newEmptyTestDB.
func newTestDB(t *testing.T) *db.DB {
	t.Helper()
	database := openTestDB(t)
	q := sqlcgen.New(database.Write)
	for _, id := range builtinPluginIDs {
		if _, err := q.UpsertPlugin(context.Background(), sqlcgen.UpsertPluginParams{
			ID:               id,
			Name:             id,
			Version:          "test",
			Protocol:         1,
			ManifestJson:     "{}",
			CapabilitiesJson: "[]",
			PermissionsJson:  "[]",
			Enabled:          0,
			Builtin:          1,
		}); err != nil {
			t.Fatalf("pre-seed %s plugin row: %v", id, err)
		}
	}
	return database
}

func newTestManager(t *testing.T, cfg Config, hooks managerHooks) *Manager {
	t.Helper()
	m, err := newManager(context.Background(), cfg, hooks)
	if err != nil {
		t.Fatalf("newManager: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// baseManifest returns a valid external manifest payload for id with a
// required text field and a secret field, declaring network + secrets.
func baseManifest(id string) map[string]any {
	return map[string]any{
		"schema":       1,
		"id":           id,
		"name":         "Plugin " + id,
		"description":  "Description of " + id,
		"version":      "1.0.0",
		"protocol":     1,
		"binary":       "bin/plugin",
		"args":         []string{"--serve"},
		"capabilities": []string{"collection"},
		"permissions": []map[string]any{
			{"name": "network", "description": "Outbound network access"},
			{"name": "secrets", "description": "Receives secret config values"},
		},
		"config": []map[string]any{
			{"name": "endpoint", "label": "Endpoint", "type": "text", "required": true},
			{"name": "token", "label": "Token", "type": "secret", "required": false},
		},
	}
}

func encodeManifest(t *testing.T, manifest any) []byte {
	t.Helper()
	switch value := manifest.(type) {
	case []byte:
		return value
	case string:
		return []byte(value)
	default:
		raw, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			t.Fatalf("marshal manifest: %v", err)
		}
		return raw
	}
}

func writeManifestOnly(t *testing.T, root, id string, manifest any) {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), encodeManifest(t, manifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

func writeBinaryAt(t *testing.T, root, id, rel string, content []byte, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(root, id, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir binary dir: %v", err)
	}
	if err := os.WriteFile(path, content, mode); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod binary: %v", err)
	}
	return path
}

func writePlugin(t *testing.T, root, id string, manifest any, binaryContent []byte) string {
	t.Helper()
	writeManifestOnly(t, root, id, manifest)
	return writeBinaryAt(t, root, id, "bin/plugin", binaryContent, 0o755)
}

func sha256Hex(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// plainHost hides the optional librarytype.Provider methods of a stubHost so
// tests can exercise the capability-absent branch.
type plainHost struct {
	pluginhost.Host
}

// stubHost implements pluginhost.Host for tests without spawning processes.
type stubHost struct {
	mu         sync.Mutex
	name       string
	caps       []string
	status     plugin.Status
	closeErr   error
	closeCalls int
	closed     bool
	// infoName overrides the initialize handshake name when non-nil, so tests
	// can simulate empty or mismatched handshake identities.
	infoName *string
	// libraryType is served by Describe/Classify when non-nil.
	libraryType *librarytype.Descriptor
}

func (s *stubHost) Nome() string {
	if s.name != "" {
		return s.name
	}
	return "stub"
}

func (s *stubHost) Buscar(ctx context.Context, query, tipo, lang string) ([]provider.ResultadoExterno, error) {
	return nil, nil
}

func (s *stubHost) BuscarDetalhe(ctx context.Context, sourceID, tipo string, langs []string) (json.RawMessage, error) {
	return json.RawMessage("{}"), nil
}

func (s *stubHost) MapearDetalhe(raw json.RawMessage) (map[string]any, error) {
	return map[string]any{}, nil
}

func (s *stubHost) Describe(ctx context.Context) (librarytype.Descriptor, error) {
	if s.libraryType == nil {
		return librarytype.Descriptor{}, fmt.Errorf("no library type")
	}
	return *s.libraryType, nil
}

func (s *stubHost) Classify(ctx context.Context, files []librarytype.FileFact) ([]librarytype.ClassifyResult, error) {
	return nil, nil
}

func (s *stubHost) Info() plugin.Info {
	name := s.Nome()
	if s.infoName != nil {
		name = *s.infoName
	}
	return plugin.Info{Name: name, Protocol: plugin.ProtocolVersion, Capabilities: append([]string{}, s.caps...)}
}

func (s *stubHost) Capabilities() []string {
	return append([]string{}, s.caps...)
}

func (s *stubHost) Status() plugin.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *stubHost) setStatus(status plugin.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

func (s *stubHost) Restart(ctx context.Context) error { return nil }

func (s *stubHost) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeCalls++
	s.closed = true
	return s.closeErr
}

func (s *stubHost) closeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeCalls
}

// logRecorder records English log messages emitted by the manager.
type logRecorder struct {
	mu    sync.Mutex
	lines []string
}

func (l *logRecorder) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *logRecorder) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := ""
	for _, line := range l.lines {
		out += line + "\n"
	}
	return out
}

// openCall records one call to the host opener.
type openCall struct {
	opts pluginhost.Options
}

// openRecorder is a test seam for pluginhost.Open.
type openRecorder struct {
	mu      sync.Mutex
	calls   []openCall
	factory func(opts pluginhost.Options) (pluginhost.Host, error)
}

func (o *openRecorder) open(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
	o.mu.Lock()
	o.calls = append(o.calls, openCall{opts: opts})
	o.mu.Unlock()
	if o.factory != nil {
		return o.factory(opts)
	}
	return nil, fmt.Errorf("unexpected host open for %s", opts.Path)
}

func (o *openRecorder) snapshot() []openCall {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]openCall{}, o.calls...)
}

func noOpenHooks(t *testing.T) (managerHooks, *logRecorder) {
	t.Helper()
	logs := &logRecorder{}
	hooks := managerHooks{
		open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
			return nil, fmt.Errorf("unexpected host open in test: %s", opts.Path)
		},
		executable: func() (string, error) { return "/host/mymediadb", nil },
		logf:       logs.logf,
	}
	return hooks, logs
}

func sqlcgenUpsertParamsFromRow(row sqlcgen.Plugin, permissionsJSON string) sqlcgen.UpsertPluginParams {
	return sqlcgen.UpsertPluginParams{
		ID:               row.ID,
		Name:             row.Name,
		Description:      row.Description,
		Version:          row.Version,
		Protocol:         row.Protocol,
		ManifestJson:     row.ManifestJson,
		BinaryPath:       row.BinaryPath,
		BinarySha256:     row.BinarySha256,
		CapabilitiesJson: row.CapabilitiesJson,
		PermissionsJson:  permissionsJSON,
		Enabled:          row.Enabled,
		Builtin:          row.Builtin,
	}
}
