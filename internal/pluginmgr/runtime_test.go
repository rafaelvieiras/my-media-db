package pluginmgr

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdbplugin"
)

func setupInstalledEnabled(t *testing.T, database *db.DB, dir string, manifest any, binary []byte) *Manager {
	t.Helper()
	ctx := context.Background()
	hooks, _ := noOpenHooks(t)
	writePlugin(t, dir, "alpha", manifest, binary)
	m := newManagerForSetup(t, Config{DB: database, Dir: dir}, hooks)
	if _, err := m.Install(ctx, "alpha"); err != nil {
		t.Fatalf("Install alpha: %v", err)
	}
	if _, err := m.SetEnabled(ctx, "alpha", true); err != nil {
		t.Fatalf("SetEnabled alpha: %v", err)
	}
	if _, err := m.PutConfig(ctx, "alpha", map[string]*string{
		"endpoint": ptr("http://api.example"),
		"token":    ptr("super-secret-token"),
	}); err != nil {
		t.Fatalf("PutConfig alpha: %v", err)
	}
	return m
}

func newManagerForSetup(t *testing.T, cfg Config, hooks managerHooks) *Manager {
	t.Helper()
	m, err := newManager(context.Background(), cfg, hooks)
	if err != nil {
		t.Fatalf("newManager: %v", err)
	}
	return m
}

func pluginIDFromOptionPath(dir, binaryPath string) string {
	rel, err := filepath.Rel(dir, binaryPath)
	if err != nil {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}

func TestBootOpensProvidersStatusAndClose(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	ctx := context.Background()

	alphaBinary := []byte("alpha-binary")
	zetaBinary := []byte("zeta-binary")
	writePlugin(t, dir, "alpha", baseManifest("alpha"), alphaBinary)
	writePlugin(t, dir, "zeta", baseManifest("zeta"), zetaBinary)

	hooks1, _ := noOpenHooks(t)
	m1 := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.0.0"}, hooks1)
	for _, id := range []string{"alpha", "zeta"} {
		if _, err := m1.Install(ctx, id); err != nil {
			t.Fatalf("Install %s: %v", id, err)
		}
		if _, err := m1.SetEnabled(ctx, id, true); err != nil {
			t.Fatalf("SetEnabled %s: %v", id, err)
		}
	}
	if _, err := m1.PutConfig(ctx, "alpha", map[string]*string{
		"endpoint": ptr("http://alpha.example"),
		"token":    ptr("alpha-secret-value"),
	}); err != nil {
		t.Fatalf("PutConfig alpha: %v", err)
	}
	if _, err := m1.SetEnabled(ctx, "tmdb", true); err != nil {
		t.Fatalf("SetEnabled tmdb: %v", err)
	}
	if _, err := m1.PutConfig(ctx, "tmdb", map[string]*string{"token": ptr("tmdb-token")}); err != nil {
		t.Fatalf("PutConfig tmdb: %v", err)
	}
	if err := m1.Close(); err != nil {
		t.Fatalf("Close m1: %v", err)
	}

	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("HTTPS_PROXY", "http://proxy.local:8080")
	t.Setenv("MYMEDIADB_SHOULD_NOT_LEAK", "leak-value")

	startedAlpha := time.Date(2026, 12, 29, 10, 20, 30, 0, time.UTC)
	startedTMDB := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	tmdbHost := &stubHost{
		name:   "tmdb",
		caps:   tmdbplugin.Capabilities(),
		status: plugin.Status{State: plugin.StateRunning, Restarts: 1, StartedAt: startedTMDB},
	}
	alphaHost := &stubHost{
		name:   "alpha",
		caps:   []string{"collection"},
		status: plugin.Status{State: plugin.StateRunning, Restarts: 2, LastError: "transient", StartedAt: startedAlpha},
	}
	zetaHost := &stubHost{
		name:   "zeta",
		caps:   []string{"collection"},
		status: plugin.Status{State: plugin.StateStopped, LastError: "down"},
	}
	recorder := &openRecorder{
		factory: func(opts pluginhost.Options) (pluginhost.Host, error) {
			if len(opts.Args) == 2 && opts.Args[0] == "plugin" && opts.Args[1] == "tmdb" {
				return tmdbHost, nil
			}
			switch pluginIDFromOptionPath(dir, opts.Path) {
			case "alpha":
				return alphaHost, nil
			case "zeta":
				return zetaHost, nil
			}
			return nil, errors.New("unexpected plugin path " + opts.Path)
		},
	}
	logs := &logRecorder{}
	hooks2 := managerHooks{
		open:       recorder.open,
		executable: func() (string, error) { return "/host/mymediadb", nil },
		logf:       logs.logf,
	}
	m2 := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.0.0"}, hooks2)

	calls := recorder.snapshot()
	if len(calls) != 3 {
		t.Fatalf("open calls = %d, want 3", len(calls))
	}
	for _, call := range calls {
		opts := call.opts
		if opts.Path == "" || !filepath.IsAbs(opts.Path) {
			t.Errorf("open path %q is not absolute", opts.Path)
		}
		if opts.CallTimeout != 10*time.Second {
			t.Errorf("open CallTimeout = %v, want 10s", opts.CallTimeout)
		}
		if opts.Env == nil {
			t.Errorf("open Env is nil for %s", opts.Path)
		}
		envText := strings.Join(opts.Env, "\n")
		if strings.Contains(envText, "MYMEDIADB_") {
			t.Errorf("open env leaked MYMEDIADB variable: %v", opts.Env)
		}
		if !strings.Contains(envText, "PATH=/usr/bin:/bin") {
			t.Errorf("open env missing PATH: %v", opts.Env)
		}
		if !strings.Contains(envText, "HTTPS_PROXY=http://proxy.local:8080") {
			t.Errorf("open env missing HTTPS_PROXY: %v", opts.Env)
		}
		if opts.Config == nil {
			t.Errorf("open Config supplier is nil for %s", opts.Path)
		}
	}

	// Inspect built-in TMDB open options and config supplier.
	var tmdbOpts pluginhost.Options
	var alphaOpts pluginhost.Options
	var zetaOpts pluginhost.Options
	for _, call := range calls {
		opts := call.opts
		if len(opts.Args) == 2 && opts.Args[0] == "plugin" && opts.Args[1] == "tmdb" {
			tmdbOpts = opts
			continue
		}
		switch pluginIDFromOptionPath(dir, opts.Path) {
		case "alpha":
			alphaOpts = opts
		case "zeta":
			zetaOpts = opts
		}
	}
	if tmdbOpts.Path != "/host/mymediadb" {
		t.Errorf("builtin path = %q", tmdbOpts.Path)
	}
	var tmdbConfig map[string]string
	if err := json.Unmarshal(tmdbOpts.Config(), &tmdbConfig); err != nil {
		t.Fatalf("builtin config supplier: %v", err)
	}
	if tmdbConfig["token"] != "tmdb-token" || tmdbConfig["api_key"] != "" {
		t.Errorf("builtin config = %+v", tmdbConfig)
	}
	if _, ok := tmdbConfig["api_key"]; !ok {
		t.Errorf("builtin config omitted api_key: %+v", tmdbConfig)
	}

	if len(alphaOpts.Args) != 1 || alphaOpts.Args[0] != "--serve" {
		t.Errorf("alpha args = %v, want [--serve]", alphaOpts.Args)
	}
	expectedAlphaPath := filepath.Join(dir, "alpha", "bin", "plugin")
	if alphaOpts.Path != expectedAlphaPath {
		t.Errorf("alpha path = %q, want %q", alphaOpts.Path, expectedAlphaPath)
	}
	var alphaConfig map[string]string
	if err := json.Unmarshal(alphaOpts.Config(), &alphaConfig); err != nil {
		t.Fatalf("alpha config supplier: %v", err)
	}
	if alphaConfig["endpoint"] != "http://alpha.example" || alphaConfig["token"] != "alpha-secret-value" {
		t.Errorf("alpha config = %+v", alphaConfig)
	}
	if _, ok := alphaConfig["token"]; !ok {
		t.Errorf("alpha config omitted secret field with granted permission: %+v", alphaConfig)
	}
	var zetaConfig map[string]string
	if err := json.Unmarshal(zetaOpts.Config(), &zetaConfig); err != nil {
		t.Fatalf("zeta config supplier: %v", err)
	}
	if len(zetaConfig) != 2 || zetaConfig["endpoint"] != "" || zetaConfig["token"] != "" {
		t.Errorf("zeta config = %+v", zetaConfig)
	}

	list, err := m2.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.RestartRequired {
		t.Error("RestartRequired = true right after boot")
	}
	byID := map[string]pluginapi.Summary{}
	for _, summary := range list.Plugins {
		byID[summary.ID] = summary
	}
	if got := byID["tmdb"]; got.Status != "running" || got.Restarts != 1 ||
		got.StartedAt != startedTMDB.UTC().Format(time.RFC3339) || !got.Enabled {
		t.Errorf("tmdb summary = %+v", got)
	}
	if got := byID["alpha"]; got.Status != "running" || got.Restarts != 2 ||
		got.LastError != "transient" || got.StartedAt != startedAlpha.UTC().Format(time.RFC3339) ||
		got.Error != "" {
		t.Errorf("alpha summary = %+v", got)
	}
	if got := byID["zeta"]; got.Status != "stopped" || got.LastError != "down" || got.StartedAt != "" {
		t.Errorf("zeta summary = %+v", got)
	}

	providers := m2.Providers()
	if len(providers) != 3 {
		t.Fatalf("Providers len = %d, want 3", len(providers))
	}
	wantOrder := []string{"tmdb", "alpha", "zeta"}
	for i, provider := range providers {
		if provider.Nome() != wantOrder[i] {
			t.Errorf("provider[%d] = %q, want %q", i, provider.Nome(), wantOrder[i])
		}
	}

	// Uninstalling an enabled plugin requires a restart; the host stays alive
	// until then.
	if err := m2.Uninstall(ctx, "alpha"); err != nil {
		t.Fatalf("Uninstall alpha: %v", err)
	}
	afterUninstall, err := m2.Get(ctx, "alpha")
	if err != nil {
		t.Fatalf("Get alpha after uninstall: %v", err)
	}
	if !afterUninstall.RestartRequired {
		t.Error("RestartRequired = false after uninstalling enabled plugin")
	}
	if afterUninstall.Installed || afterUninstall.Status != "discovered" {
		t.Errorf("alpha after uninstall = %+v", afterUninstall.Summary)
	}
	if len(m2.Providers()) != 3 {
		t.Errorf("runtime host removed before restart")
	}

	if err := m2.Close(); err != nil {
		t.Fatalf("Close m2: %v", err)
	}
	if tmdbHost.closeCount() != 1 || alphaHost.closeCount() != 1 || zetaHost.closeCount() != 1 {
		t.Errorf("close counts = tmdb:%d alpha:%d zeta:%d, want 1 each",
			tmdbHost.closeCount(), alphaHost.closeCount(), zetaHost.closeCount())
	}
	if err := m2.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if tmdbHost.closeCount() != 1 || alphaHost.closeCount() != 1 || zetaHost.closeCount() != 1 {
		t.Errorf("second Close closed hosts again")
	}
	if len(m2.Providers()) != 0 {
		t.Errorf("Providers after Close = %d, want 0", len(m2.Providers()))
	}
}

func TestBootIntegrityAndMissingFailures(t *testing.T) {
	ctx := context.Background()
	binary := []byte("original-binary")

	t.Run("tampered binary is integrity_failed", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		m1 := setupInstalledEnabled(t, database, dir, baseManifest("alpha"), binary)
		if err := m1.Close(); err != nil {
			t.Fatalf("Close m1: %v", err)
		}
		tampered := []byte("tampered-binary")
		writeBinaryAt(t, dir, "alpha", "bin/plugin", tampered, 0o755)

		recorder := &openRecorder{}
		logs := &logRecorder{}
		hooks := managerHooks{
			open:       recorder.open,
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       logs.logf,
		}
		m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
		detail, err := m2.Get(ctx, "alpha")
		if err != nil {
			t.Fatalf("Get alpha: %v", err)
		}
		if detail.Status != "integrity_failed" {
			t.Errorf("status = %q, want integrity_failed", detail.Status)
		}
		for _, want := range []string{sha256Hex(binary), sha256Hex(tampered)} {
			if !strings.Contains(detail.Error, want) {
				t.Errorf("integrity error %q does not mention hash %s", detail.Error, want)
			}
		}
		if detail.LastError != detail.Error || detail.Error == "" {
			t.Errorf("error/last_error = %q/%q", detail.Error, detail.LastError)
		}
		if strings.Contains(detail.Error, "super-secret-token") || strings.Contains(logs.all(), "super-secret-token") {
			t.Errorf("secret leaked in error/log: %q / %q", detail.Error, logs.all())
		}
		if len(recorder.snapshot()) != 0 {
			t.Error("host was opened despite integrity failure")
		}
		if len(m2.Providers()) != 0 {
			t.Error("Providers not empty after integrity failure")
		}
		if !strings.Contains(logs.all(), "pluginmgr") || !strings.Contains(logs.all(), "alpha") {
			t.Errorf("log missing English failure message: %q", logs.all())
		}
	})

	t.Run("manifest changed or invalid is integrity_failed", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		m1 := setupInstalledEnabled(t, database, dir, baseManifest("alpha"), binary)
		if err := m1.Close(); err != nil {
			t.Fatalf("Close m1: %v", err)
		}
		changed := baseManifest("alpha")
		changed["version"] = "9.9.9"
		writeManifestOnly(t, dir, "alpha", changed)

		hooks, logs := noOpenHooks(t)
		m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
		detail, err := m2.Get(ctx, "alpha")
		if err != nil {
			t.Fatalf("Get alpha: %v", err)
		}
		if detail.Status != "integrity_failed" || detail.Error == "" {
			t.Errorf("changed manifest detail = %+v", detail.Summary)
		}
		if !strings.Contains(logs.all(), "pluginmgr") {
			t.Errorf("manifest failure not logged: %q", logs.all())
		}

		writeManifestOnly(t, dir, "alpha", "{not json")
		hooks2, _ := noOpenHooks(t)
		m3 := newTestManager(t, Config{DB: database, Dir: dir}, hooks2)
		detail, err = m3.Get(ctx, "alpha")
		if err != nil {
			t.Fatalf("Get alpha invalid manifest: %v", err)
		}
		if detail.Status != "integrity_failed" || detail.Error == "" {
			t.Errorf("invalid manifest detail = %+v", detail.Summary)
		}
	})

	t.Run("missing manifest is missing", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		m1 := setupInstalledEnabled(t, database, dir, baseManifest("alpha"), binary)
		if err := m1.Close(); err != nil {
			t.Fatalf("Close m1: %v", err)
		}
		if err := os.Remove(filepath.Join(dir, "alpha", "manifest.json")); err != nil {
			t.Fatal(err)
		}
		hooks, logs := noOpenHooks(t)
		m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
		detail, err := m2.Get(ctx, "alpha")
		if err != nil {
			t.Fatalf("Get alpha: %v", err)
		}
		if detail.Status != "missing" || detail.Error == "" {
			t.Errorf("missing manifest detail = %+v", detail.Summary)
		}
		if len(m2.Providers()) != 0 {
			t.Error("Providers not empty after missing manifest")
		}
		if !strings.Contains(logs.all(), "pluginmgr") {
			t.Errorf("missing manifest failure not logged: %q", logs.all())
		}
	})

	t.Run("missing binary is missing", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		m1 := setupInstalledEnabled(t, database, dir, baseManifest("alpha"), binary)
		if err := m1.Close(); err != nil {
			t.Fatalf("Close m1: %v", err)
		}
		if err := os.Remove(filepath.Join(dir, "alpha", "bin", "plugin")); err != nil {
			t.Fatal(err)
		}
		hooks, _ := noOpenHooks(t)
		m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
		detail, err := m2.Get(ctx, "alpha")
		if err != nil {
			t.Fatalf("Get alpha: %v", err)
		}
		if detail.Status != "missing" || detail.Error == "" {
			t.Errorf("missing binary detail = %+v", detail.Summary)
		}
	})

	t.Run("host open failure records error status", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		m1 := setupInstalledEnabled(t, database, dir, baseManifest("alpha"), binary)
		if err := m1.Close(); err != nil {
			t.Fatalf("Close m1: %v", err)
		}
		logs := &logRecorder{}
		hooks := managerHooks{
			open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
				return nil, errors.New("simulated start failure")
			},
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       logs.logf,
		}
		m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
		detail, err := m2.Get(ctx, "alpha")
		if err != nil {
			t.Fatalf("Get alpha: %v", err)
		}
		if detail.Status != "error" {
			t.Errorf("status = %q, want error", detail.Status)
		}
		if !strings.Contains(detail.Error, "simulated start failure") || detail.LastError != detail.Error {
			t.Errorf("error/last_error = %q/%q", detail.Error, detail.LastError)
		}
		if len(m2.Providers()) != 0 {
			t.Error("Providers not empty after open failure")
		}
		if !strings.Contains(logs.all(), "pluginmgr") || !strings.Contains(logs.all(), "simulated start failure") {
			t.Errorf("open failure not logged: %q", logs.all())
		}
	})

	t.Run("capability superset closes host and errors", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		m1 := setupInstalledEnabled(t, database, dir, baseManifest("alpha"), binary)
		if err := m1.Close(); err != nil {
			t.Fatalf("Close m1: %v", err)
		}
		host := &stubHost{name: "alpha", caps: []string{"collection", "series"}}
		recorder := &openRecorder{
			factory: func(opts pluginhost.Options) (pluginhost.Host, error) { return host, nil },
		}
		logs := &logRecorder{}
		hooks := managerHooks{
			open:       recorder.open,
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       logs.logf,
		}
		m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
		detail, err := m2.Get(ctx, "alpha")
		if err != nil {
			t.Fatalf("Get alpha: %v", err)
		}
		if detail.Status != "error" {
			t.Errorf("status = %q, want error", detail.Status)
		}
		if !strings.Contains(detail.Error, "series") && !strings.Contains(detail.Error, "capabilit") {
			t.Errorf("capability mismatch error = %q", detail.Error)
		}
		if host.closeCount() != 1 {
			t.Errorf("host close count = %d, want 1 after capability rejection", host.closeCount())
		}
		if len(m2.Providers()) != 0 {
			t.Error("Providers not empty after capability rejection")
		}
		if !strings.Contains(logs.all(), "pluginmgr") {
			t.Errorf("capability failure not logged: %q", logs.all())
		}
	})

	t.Run("disabled plugin does not open", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		hooks1, _ := noOpenHooks(t)
		writePlugin(t, dir, "alpha", baseManifest("alpha"), binary)
		m1 := newTestManager(t, Config{DB: database, Dir: dir}, hooks1)
		if _, err := m1.Install(ctx, "alpha"); err != nil {
			t.Fatalf("Install alpha: %v", err)
		}
		if err := m1.Close(); err != nil {
			t.Fatalf("Close m1: %v", err)
		}
		recorder := &openRecorder{}
		hooks2 := managerHooks{
			open:       recorder.open,
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       func(string, ...any) {},
		}
		m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks2)
		detail, err := m2.Get(ctx, "alpha")
		if err != nil {
			t.Fatalf("Get alpha: %v", err)
		}
		if detail.Status != "disabled" || detail.Enabled {
			t.Errorf("disabled detail = %+v", detail.Summary)
		}
		if len(recorder.snapshot()) != 0 {
			t.Errorf("disabled plugin opened %d hosts", len(recorder.snapshot()))
		}
		if len(m2.Providers()) != 0 {
			t.Error("Providers not empty for disabled plugin")
		}
	})

	t.Run("builtin open failure records error", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		hooks1, _ := noOpenHooks(t)
		m1 := newTestManager(t, Config{DB: database, Dir: dir}, hooks1)
		if _, err := m1.SetEnabled(ctx, "tmdb", true); err != nil {
			t.Fatalf("SetEnabled tmdb: %v", err)
		}
		if err := m1.Close(); err != nil {
			t.Fatalf("Close m1: %v", err)
		}
		logs := &logRecorder{}
		hooks2 := managerHooks{
			open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
				return nil, errors.New("builtin start failed")
			},
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       logs.logf,
		}
		m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks2)
		detail, err := m2.Get(ctx, "tmdb")
		if err != nil {
			t.Fatalf("Get tmdb: %v", err)
		}
		if detail.Status != "error" || !strings.Contains(detail.Error, "builtin start failed") {
			t.Errorf("tmdb detail = %+v", detail.Summary)
		}
		if len(m2.Providers()) != 0 {
			t.Error("Providers not empty after builtin open failure")
		}
		if !strings.Contains(logs.all(), "pluginmgr") || !strings.Contains(logs.all(), "tmdb") {
			t.Errorf("builtin failure not logged: %q", logs.all())
		}
	})
}

func TestBootHandshakeIdentity(t *testing.T) {
	ctx := context.Background()
	binary := []byte("plugin-binary")

	installEnabledExternal := func(t *testing.T, database *db.DB, dir, id string) {
		t.Helper()
		hooks, _ := noOpenHooks(t)
		writePlugin(t, dir, id, baseManifest(id), binary)
		m := newManagerForSetup(t, Config{DB: database, Dir: dir}, hooks)
		if _, err := m.Install(ctx, id); err != nil {
			t.Fatalf("Install %s: %v", id, err)
		}
		if _, err := m.SetEnabled(ctx, id, true); err != nil {
			t.Fatalf("SetEnabled %s: %v", id, err)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close setup %s: %v", id, err)
		}
	}

	t.Run("matching handshake name boots", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		installEnabledExternal(t, database, dir, "acme")
		host := &stubHost{name: "acme", caps: []string{"collection"}, status: plugin.Status{State: plugin.StateRunning}}
		hooks := managerHooks{
			open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
				return host, nil
			},
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       func(string, ...any) {},
		}
		m := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
		detail, err := m.Get(ctx, "acme")
		if err != nil {
			t.Fatalf("Get acme: %v", err)
		}
		if detail.Status != statusRunning || detail.Error != "" {
			t.Errorf("acme detail = %+v, want running without error", detail.Summary)
		}
		if len(m.Providers()) != 1 || m.Providers()[0].Nome() != "acme" {
			t.Errorf("Providers = %v, want the acme host", m.Providers())
		}
	})

	t.Run("external handshake name tmdb is rejected for pinned id acme", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		installEnabledExternal(t, database, dir, "acme")
		host := &stubHost{name: "tmdb", caps: []string{"collection"}}
		logs := &logRecorder{}
		hooks := managerHooks{
			open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
				return host, nil
			},
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       logs.logf,
		}
		m := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
		detail, err := m.Get(ctx, "acme")
		if err != nil {
			t.Fatalf("Get acme: %v", err)
		}
		if detail.Status != statusError {
			t.Errorf("status = %q, want error", detail.Status)
		}
		wantErr := `initialize name "tmdb" does not match pinned id "acme"`
		if !strings.Contains(detail.Error, wantErr) || detail.LastError != detail.Error {
			t.Errorf("error/last_error = %q/%q, want %q", detail.Error, detail.LastError, wantErr)
		}
		if host.closeCount() != 1 {
			t.Errorf("host close count = %d, want 1 on identity mismatch", host.closeCount())
		}
		if len(m.Providers()) != 0 {
			t.Error("Providers not empty after identity mismatch")
		}
		if !strings.Contains(logs.all(), "does not match pinned id") {
			t.Errorf("identity mismatch not logged: %q", logs.all())
		}
	})

	t.Run("empty and whitespace handshake names are rejected", func(t *testing.T) {
		for _, handshake := range []string{"", "   "} {
			database := newTestDB(t)
			dir := t.TempDir()
			installEnabledExternal(t, database, dir, "acme")
			host := &stubHost{caps: []string{"collection"}, infoName: ptr(handshake)}
			hooks := managerHooks{
				open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
					return host, nil
				},
				executable: func() (string, error) { return "/host/mymediadb", nil },
				logf:       func(string, ...any) {},
			}
			m := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
			detail, err := m.Get(ctx, "acme")
			if err != nil {
				t.Fatalf("Get acme: %v", err)
			}
			if detail.Status != statusError || !strings.Contains(detail.Error, "does not match pinned id") {
				t.Errorf("handshake %q detail = %+v, want identity mismatch error", handshake, detail.Summary)
			}
			if host.closeCount() != 1 || len(m.Providers()) != 0 {
				t.Errorf("handshake %q: close count %d, providers %d; want 1 and 0",
					handshake, host.closeCount(), len(m.Providers()))
			}
		}
	})

	t.Run("duplicate handshake name fails for the other pinned id", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		installEnabledExternal(t, database, dir, "alpha")
		installEnabledExternal(t, database, dir, "beta")
		alphaHost := &stubHost{name: "alpha", caps: []string{"collection"}, status: plugin.Status{State: plugin.StateRunning}}
		betaHost := &stubHost{name: "alpha", caps: []string{"collection"}}
		logs := &logRecorder{}
		hooks := managerHooks{
			open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
				switch pluginIDFromOptionPath(dir, opts.Path) {
				case "alpha":
					return alphaHost, nil
				case "beta":
					return betaHost, nil
				}
				return nil, errors.New("unexpected path " + opts.Path)
			},
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       logs.logf,
		}
		m := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
		alphaDetail, err := m.Get(ctx, "alpha")
		if err != nil {
			t.Fatalf("Get alpha: %v", err)
		}
		if alphaDetail.Status != statusRunning {
			t.Errorf("alpha status = %q, want running", alphaDetail.Status)
		}
		betaDetail, err := m.Get(ctx, "beta")
		if err != nil {
			t.Fatalf("Get beta: %v", err)
		}
		if betaDetail.Status != statusError || !strings.Contains(betaDetail.Error, `initialize name "alpha" does not match pinned id "beta"`) {
			t.Errorf("beta detail = %+v, want identity mismatch error", betaDetail.Summary)
		}
		if betaHost.closeCount() != 1 {
			t.Errorf("beta host close count = %d, want 1", betaHost.closeCount())
		}
		providers := m.Providers()
		if len(providers) != 1 || providers[0].Nome() != "alpha" {
			t.Errorf("Providers = %v, want only alpha", providers)
		}
	})

	t.Run("builtin handshake mismatch is rejected", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		hooks1, _ := noOpenHooks(t)
		m1 := newManagerForSetup(t, Config{DB: database, Dir: dir}, hooks1)
		if _, err := m1.SetEnabled(ctx, "tmdb", true); err != nil {
			t.Fatalf("SetEnabled tmdb: %v", err)
		}
		if err := m1.Close(); err != nil {
			t.Fatalf("Close m1: %v", err)
		}
		host := &stubHost{name: "other", caps: tmdbplugin.Capabilities()}
		logs := &logRecorder{}
		hooks2 := managerHooks{
			open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
				return host, nil
			},
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       logs.logf,
		}
		m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks2)
		detail, err := m2.Get(ctx, "tmdb")
		if err != nil {
			t.Fatalf("Get tmdb: %v", err)
		}
		if detail.Status != statusError || !strings.Contains(detail.Error, `initialize name "other" does not match pinned id "tmdb"`) {
			t.Errorf("tmdb detail = %+v, want identity mismatch error", detail.Summary)
		}
		if host.closeCount() != 1 {
			t.Errorf("builtin host close count = %d, want 1", host.closeCount())
		}
		if len(m2.Providers()) != 0 {
			t.Error("Providers not empty after builtin identity mismatch")
		}
		if !strings.Contains(logs.all(), "does not match pinned id") {
			t.Errorf("builtin identity mismatch not logged: %q", logs.all())
		}
	})
}

func TestBootSecretPermissionFiltering(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	ctx := context.Background()
	hooks1, _ := noOpenHooks(t)
	writePlugin(t, dir, "alpha", baseManifest("alpha"), []byte("binary"))
	m1 := newTestManager(t, Config{DB: database, Dir: dir}, hooks1)
	if _, err := m1.Install(ctx, "alpha"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := m1.PutConfig(ctx, "alpha", map[string]*string{
		"endpoint": ptr("http://visible"),
		"token":    ptr("hidden-secret"),
	}); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if _, err := m1.SetEnabled(ctx, "alpha", true); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	row, err := m1.readQ().GetPlugin(ctx, "alpha")
	if err != nil {
		t.Fatalf("GetPlugin: %v", err)
	}
	perms := decodePermissions(row.PermissionsJson)
	for i := range perms {
		if perms[i].Name == permissionSecrets {
			perms[i].Granted = false
		}
	}
	rawPerms, err := json.Marshal(perms)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m1.writeQ().UpsertPlugin(ctx, sqlcgenUpsertParamsFromRow(row, string(rawPerms))); err != nil {
		t.Fatalf("update permissions: %v", err)
	}
	if err := m1.Close(); err != nil {
		t.Fatalf("Close m1: %v", err)
	}

	host := &stubHost{name: "alpha", caps: []string{"collection"}}
	recorder := &openRecorder{
		factory: func(opts pluginhost.Options) (pluginhost.Host, error) { return host, nil },
	}
	hooks2 := managerHooks{
		open:       recorder.open,
		executable: func() (string, error) { return "/host/mymediadb", nil },
		logf:       func(string, ...any) {},
	}
	m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks2)
	calls := recorder.snapshot()
	if len(calls) != 1 {
		t.Fatalf("open calls = %d, want 1", len(calls))
	}
	var config map[string]string
	if err := json.Unmarshal(calls[0].opts.Config(), &config); err != nil {
		t.Fatalf("config supplier: %v", err)
	}
	if config["endpoint"] != "http://visible" {
		t.Errorf("config endpoint = %q", config["endpoint"])
	}
	if _, exists := config["token"]; exists {
		t.Errorf("secret field sent without granted secrets permission: %+v", config)
	}
	if len(m2.Providers()) != 1 {
		t.Errorf("Providers len = %d, want 1", len(m2.Providers()))
	}
}

func TestCloseCollectsErrorsAndIsIdempotent(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	ctx := context.Background()
	hooks1, _ := noOpenHooks(t)
	writePlugin(t, dir, "alpha", baseManifest("alpha"), []byte("a"))
	writePlugin(t, dir, "zeta", baseManifest("zeta"), []byte("z"))
	m1 := newTestManager(t, Config{DB: database, Dir: dir}, hooks1)
	for _, id := range []string{"alpha", "zeta"} {
		if _, err := m1.Install(ctx, id); err != nil {
			t.Fatalf("Install %s: %v", id, err)
		}
		if _, err := m1.SetEnabled(ctx, id, true); err != nil {
			t.Fatalf("SetEnabled %s: %v", id, err)
		}
	}
	if err := m1.Close(); err != nil {
		t.Fatalf("Close m1: %v", err)
	}

	alphaHost := &stubHost{name: "alpha", caps: []string{"collection"}, closeErr: errors.New("alpha close failed")}
	zetaHost := &stubHost{name: "zeta", caps: []string{"collection"}, closeErr: errors.New("zeta close failed")}
	recorder := &openRecorder{
		factory: func(opts pluginhost.Options) (pluginhost.Host, error) {
			switch pluginIDFromOptionPath(dir, opts.Path) {
			case "alpha":
				return alphaHost, nil
			case "zeta":
				return zetaHost, nil
			}
			return nil, errors.New("unexpected path " + opts.Path)
		},
	}
	hooks2 := managerHooks{
		open:       recorder.open,
		executable: func() (string, error) { return "/host/mymediadb", nil },
		logf:       func(string, ...any) {},
	}
	m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks2)
	err := m2.Close()
	if err == nil {
		t.Fatal("Close returned nil, want collected errors")
	}
	for _, want := range []string{"alpha close failed", "zeta close failed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Close error %q missing %q", err, want)
		}
	}
	if alphaHost.closeCount() != 1 || zetaHost.closeCount() != 1 {
		t.Errorf("close counts = %d/%d, want 1/1", alphaHost.closeCount(), zetaHost.closeCount())
	}
	if err := m2.Close(); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
	if alphaHost.closeCount() != 1 || zetaHost.closeCount() != 1 {
		t.Errorf("second Close closed hosts again")
	}
	if len(m2.Providers()) != 0 {
		t.Errorf("Providers after Close = %d, want 0", len(m2.Providers()))
	}
}
