package pluginmgr

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
)

func TestListDiscoveryAndGet(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	hooks, _ := noOpenHooks(t)

	alphaBinary := []byte("#!/bin/sh\necho alpha\n")
	writePlugin(t, dir, "alpha", baseManifest("alpha"), alphaBinary)

	beta := map[string]any{
		"schema":   1,
		"id":       "beta",
		"name":     "Beta",
		"version":  "2.0.0",
		"protocol": 1,
		"binary":   "bin/plugin",
	}
	writePlugin(t, dir, "beta", beta, []byte("beta-binary"))

	// Invalid JSON manifest.
	writeManifestOnly(t, dir, "broken", "{not json")
	writeBinaryAt(t, dir, "broken", "bin/plugin", []byte("x"), 0o755)

	// manifest id does not match directory name.
	mismatch := baseManifest("other")
	writePlugin(t, dir, "mismatch", mismatch, []byte("x"))

	// manifest binary escapes the plugin directory.
	escape := baseManifest("escape")
	escape["binary"] = "../outside"
	writePlugin(t, dir, "escape", escape, []byte("x"))

	// Unrelated directory without manifest and hidden directory are ignored.
	if err := os.MkdirAll(filepath.Join(dir, "no-manifest"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePlugin(t, dir, ".hidden", baseManifest(".hidden"), []byte("x"))
	if err := os.WriteFile(filepath.Join(dir, "stray-file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := newTestManager(t, Config{DB: database, Dir: dir, Version: "9.9.9"}, hooks)
	list, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.Plugins == nil {
		t.Fatal("ListResult.Plugins is nil")
	}
	if list.PluginsDir != dir {
		t.Errorf("PluginsDir = %q, want %q", list.PluginsDir, dir)
	}
	if list.RestartRequired {
		t.Error("RestartRequired = true, want false at boot")
	}
	byID := make(map[string]pluginapi.Summary)
	var ids []string
	for _, summary := range list.Plugins {
		byID[summary.ID] = summary
		ids = append(ids, summary.ID)
	}
	wantIDs := []string{"alpha", "beta", "broken", "escape", "fanarttv", "imvdb", "mismatch", "tmdb"}
	if len(ids) != len(wantIDs) {
		t.Fatalf("ids = %v, want %v", ids, wantIDs)
	}
	for i, id := range wantIDs {
		if ids[i] != id {
			t.Fatalf("ids = %v, want %v", ids, wantIDs)
		}
	}

	// Built-in TMDB row is seeded and listed as installed/disabled (both bundled
	// rows are pre-seeded disabled in newTestDB).
	tmdbSummary := byID["tmdb"]
	if !tmdbSummary.Builtin || !tmdbSummary.Installed || tmdbSummary.Enabled {
		t.Errorf("tmdb summary flags = %+v", tmdbSummary)
	}
	if tmdbSummary.Status != "disabled" {
		t.Errorf("tmdb status = %q, want disabled", tmdbSummary.Status)
	}
	if tmdbSummary.Name != "TMDB" || tmdbSummary.Version != "9.9.9" || tmdbSummary.Protocol != 1 {
		t.Errorf("tmdb metadata = %+v", tmdbSummary)
	}
	if len(tmdbSummary.Capabilities) == 0 {
		t.Errorf("tmdb capabilities empty")
	}
	if len(tmdbSummary.Permissions) != 2 {
		t.Errorf("tmdb permissions = %+v", tmdbSummary.Permissions)
	}
	for _, p := range tmdbSummary.Permissions {
		if !p.Granted || (p.Name != "network" && p.Name != "secrets") {
			t.Errorf("tmdb permission = %+v", p)
		}
	}

	alphaSummary := byID["alpha"]
	if alphaSummary.Installed || alphaSummary.Enabled || alphaSummary.Status != "discovered" {
		t.Errorf("alpha summary = %+v", alphaSummary)
	}
	if alphaSummary.Checksum != sha256Hex(alphaBinary) {
		t.Errorf("alpha checksum = %q, want %q", alphaSummary.Checksum, sha256Hex(alphaBinary))
	}
	if alphaSummary.Configured {
		t.Errorf("alpha configured = true, want false (required field empty)")
	}
	if len(alphaSummary.Permissions) != 2 {
		t.Fatalf("alpha permissions = %+v", alphaSummary.Permissions)
	}
	for _, p := range alphaSummary.Permissions {
		if p.Granted {
			t.Errorf("discovered permission granted = %+v", p)
		}
	}
	if len(alphaSummary.Capabilities) != 1 || alphaSummary.Capabilities[0] != "collection" {
		t.Errorf("alpha capabilities = %v", alphaSummary.Capabilities)
	}
	if alphaSummary.Protocol != 1 || alphaSummary.Version != "1.0.0" {
		t.Errorf("alpha metadata = %+v", alphaSummary)
	}

	brokenSummary := byID["broken"]
	if brokenSummary.Installed || brokenSummary.Status != "invalid" || brokenSummary.Error == "" {
		t.Errorf("broken summary = %+v", brokenSummary)
	}
	for _, id := range []string{"escape", "mismatch"} {
		summary := byID[id]
		if summary.Status != "invalid" || summary.Error == "" || summary.Checksum != "" {
			t.Errorf("%s summary = %+v", id, summary)
		}
	}
	if _, ok := byID["no-manifest"]; ok {
		t.Error("directory without manifest should not be listed")
	}
	if _, ok := byID[".hidden"]; ok {
		t.Error("hidden directory should not be listed")
	}

	// Get discovered plugin returns its config schema with undefined values.
	detail, err := m.Get(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("Get alpha: %v", err)
	}
	if len(detail.ConfigFields) != 2 {
		t.Fatalf("alpha ConfigFields = %+v", detail.ConfigFields)
	}
	for _, field := range detail.ConfigFields {
		if field.Defined || field.Source != "" || field.Value != nil {
			t.Errorf("discovered field = %+v", field)
		}
	}
	if detail.RestartRequired {
		t.Error("Get alpha RestartRequired = true")
	}

	// Get invalid entry returns an invalid detail without an error.
	brokenDetail, err := m.Get(context.Background(), "broken")
	if err != nil {
		t.Fatalf("Get broken: %v", err)
	}
	if brokenDetail.Status != "invalid" || brokenDetail.Error == "" {
		t.Errorf("broken detail = %+v", brokenDetail)
	}
	if brokenDetail.ConfigFields == nil {
		t.Error("broken ConfigFields is nil")
	}

	if _, err := m.Get(context.Background(), "does-not-exist"); !errors.Is(err, pluginapi.ErrNotFound) {
		t.Errorf("Get missing error = %v, want ErrNotFound", err)
	}
}

func TestListMissingPluginsDir(t *testing.T) {
	database := newTestDB(t)
	hooks, _ := noOpenHooks(t)
	dir := filepath.Join(t.TempDir(), "does-not-exist")
	m := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
	list, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List with missing dir: %v", err)
	}
	if list.Plugins == nil || len(list.Plugins) != 3 || list.Plugins[0].ID != "fanarttv" || list.Plugins[1].ID != "imvdb" || list.Plugins[2].ID != "tmdb" {
		t.Fatalf("plugins = %+v", list.Plugins)
	}
	if _, err := m.Install(context.Background(), "nope"); !errors.Is(err, pluginapi.ErrNotFound) {
		t.Errorf("Install missing error = %v, want ErrNotFound", err)
	}
}

func TestInstallRepinConfigAndUninstall(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	hooks, _ := noOpenHooks(t)
	ctx := context.Background()

	binaryV1 := []byte("plugin-binary-v1")
	writePlugin(t, dir, "alpha", baseManifest("alpha"), binaryV1)

	m := newTestManager(t, Config{DB: database, Dir: dir, Version: "v1"}, hooks)

	// Before install the plugin is discovered only.
	if _, err := m.SetEnabled(ctx, "alpha", true); !errors.Is(err, pluginapi.ErrNotFound) {
		t.Errorf("SetEnabled before install = %v, want ErrNotFound", err)
	}
	if _, err := m.PutConfig(ctx, "alpha", map[string]*string{"endpoint": ptr("x")}); !errors.Is(err, pluginapi.ErrNotFound) {
		t.Errorf("PutConfig before install = %v, want ErrNotFound", err)
	}

	installed, err := m.Install(ctx, "alpha")
	if err != nil {
		t.Fatalf("Install alpha: %v", err)
	}
	if !installed.Installed || installed.Enabled || installed.Status != "disabled" {
		t.Errorf("installed detail = %+v", installed.Summary)
	}
	if installed.Checksum != sha256Hex(binaryV1) {
		t.Errorf("checksum = %q, want %q", installed.Checksum, sha256Hex(binaryV1))
	}
	if installed.Version != "1.0.0" {
		t.Errorf("version = %q", installed.Version)
	}
	if !installed.RestartRequired {
		t.Error("Install RestartRequired = false, want true")
	}
	for _, permission := range installed.Permissions {
		if !permission.Granted {
			t.Errorf("installed permission not granted: %+v", permission)
		}
	}

	// Persisted row carries pinned checksum, relative path, canonical manifest.
	row, err := m.readQ().GetPlugin(ctx, "alpha")
	if err != nil {
		t.Fatalf("GetPlugin row: %v", err)
	}
	if row.BinaryPath != "bin/plugin" || row.BinarySha256 != sha256Hex(binaryV1) {
		t.Errorf("row binary fields = %+v", row)
	}
	if row.Builtin != 0 || row.Enabled != 0 || row.Protocol != 1 {
		t.Errorf("row flags = %+v", row)
	}
	parsedManifest, err := parseManifest([]byte(row.ManifestJson), "alpha")
	if err != nil {
		t.Fatalf("stored manifest invalid: %v", err)
	}
	canonical, err := parsedManifest.canonicalJSON()
	if err != nil || canonical != row.ManifestJson {
		t.Errorf("stored manifest is not canonical: %v\n%s", err, row.ManifestJson)
	}
	if row.CapabilitiesJson != `["collection"]` {
		t.Errorf("CapabilitiesJson = %s", row.CapabilitiesJson)
	}

	// List now shows the installed row and does not duplicate the directory.
	list, err := m.List(ctx)
	if err != nil {
		t.Fatalf("List after install: %v", err)
	}
	alphaCount := 0
	for _, summary := range list.Plugins {
		if summary.ID == "alpha" {
			alphaCount++
			if !summary.Installed || summary.Status != "disabled" || summary.InstalledAt == "" {
				t.Errorf("alpha summary after install = %+v", summary)
			}
		}
	}
	if alphaCount != 1 {
		t.Errorf("alpha listed %d times, want 1", alphaCount)
	}

	// Config works before enabling and is preserved across re-pin.
	configured, err := m.PutConfig(ctx, "alpha", map[string]*string{
		"endpoint": ptr("http://api.example"),
		"token":    ptr("s3cr3t"),
	})
	if err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if !configured.Configured {
		t.Error("Configured = false after required endpoint set")
	}

	enabledDetail, err := m.SetEnabled(ctx, "alpha", true)
	if err != nil {
		t.Fatalf("SetEnabled true: %v", err)
	}
	if !enabledDetail.Enabled {
		t.Error("SetEnabled true did not persist enabled")
	}
	if enabledDetail.Enabled && enabledDetail.Status != "stopped" {
		t.Errorf("status after enable without restart = %q, want stopped", enabledDetail.Status)
	}

	// Tamper on disk; installed row remains the DB snapshot until Install re-pins.
	binaryV2 := []byte("plugin-binary-v2")
	writeBinaryAt(t, dir, "alpha", "bin/plugin", binaryV2, 0o755)
	manifestV2 := baseManifest("alpha")
	manifestV2["version"] = "2.0.0"
	manifestV2["config"] = []map[string]any{
		{"name": "endpoint", "label": "Endpoint", "type": "text", "required": true},
		{"name": "token", "label": "Token", "type": "secret", "required": false},
	}
	writeManifestOnly(t, dir, "alpha", manifestV2)

	listed, err := m.Get(ctx, "alpha")
	if err != nil {
		t.Fatalf("Get after tamper: %v", err)
	}
	if listed.Version != "1.0.0" || listed.Checksum != sha256Hex(binaryV1) {
		t.Errorf("installed snapshot changed before reinstall: %+v", listed.Summary)
	}

	repinned, err := m.Install(ctx, "alpha")
	if err != nil {
		t.Fatalf("Install re-pin: %v", err)
	}
	if repinned.Version != "2.0.0" || repinned.Checksum != sha256Hex(binaryV2) {
		t.Errorf("re-pinned detail = %+v", repinned.Summary)
	}
	if !repinned.Enabled {
		t.Error("Install re-pin did not preserve enabled flag")
	}
	if !repinned.RestartRequired {
		t.Error("Install re-pin RestartRequired = false, want true")
	}
	var endpointField, tokenField *pluginapi.ConfigField
	for i := range repinned.ConfigFields {
		switch repinned.ConfigFields[i].Name {
		case "endpoint":
			endpointField = &repinned.ConfigFields[i]
		case "token":
			tokenField = &repinned.ConfigFields[i]
		}
	}
	if endpointField == nil || !endpointField.Defined || endpointField.Value == nil || *endpointField.Value != "http://api.example" {
		t.Errorf("config not preserved after re-pin: %+v", endpointField)
	}
	if tokenField == nil || !tokenField.Defined || tokenField.Value != nil {
		t.Errorf("secret config not preserved/redacted after re-pin: %+v", tokenField)
	}

	// Built-in idempotent operations (both bundled plugins).
	for _, id := range []string{"tmdb", "fanarttv", "imvdb"} {
		builtinDetail, err := m.Install(ctx, id)
		if err != nil {
			t.Fatalf("Install %s: %v", id, err)
		}
		if !builtinDetail.Builtin || !builtinDetail.Installed {
			t.Errorf("Install %s detail = %+v", id, builtinDetail.Summary)
		}
		if err := m.Uninstall(ctx, id); !errors.Is(err, pluginapi.ErrConflict) {
			t.Errorf("Uninstall %s = %v, want ErrConflict", id, err)
		}
	}

	if _, err := m.Install(ctx, "missing"); !errors.Is(err, pluginapi.ErrNotFound) {
		t.Errorf("Install missing = %v, want ErrNotFound", err)
	}
	writeManifestOnly(t, dir, "broken", "{invalid")
	if _, err := m.Install(ctx, "broken"); !errors.Is(err, pluginapi.ErrInvalid) {
		t.Errorf("Install invalid = %v, want ErrInvalid", err)
	}
	if err := m.Uninstall(ctx, "missing"); !errors.Is(err, pluginapi.ErrNotFound) {
		t.Errorf("Uninstall missing = %v, want ErrNotFound", err)
	}

	// Uninstall removes row and config but leaves files on disk.
	if err := m.Uninstall(ctx, "alpha"); err != nil {
		t.Fatalf("Uninstall alpha: %v", err)
	}
	if _, err := m.readQ().GetPlugin(ctx, "alpha"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("plugin row after uninstall: %v", err)
	}
	if _, err := m.readQ().GetPluginConfig(ctx, "alpha"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("plugin config after uninstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "alpha", "bin", "plugin")); err != nil {
		t.Errorf("uninstall removed files: %v", err)
	}
	// The directory is discovered again.
	afterUninstall, err := m.Get(ctx, "alpha")
	if err != nil {
		t.Fatalf("Get after uninstall: %v", err)
	}
	if afterUninstall.Installed || afterUninstall.Status != "discovered" {
		t.Errorf("alpha after uninstall = %+v", afterUninstall.Summary)
	}
	// Net topology equals boot (only the two bundled rows): no restart required.
	if afterUninstall.RestartRequired {
		t.Error("RestartRequired after install+uninstall in same boot = true, want false")
	}
}

func TestSetEnabledRestartRequired(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	hooks, _ := noOpenHooks(t)
	ctx := context.Background()

	writePlugin(t, dir, "alpha", baseManifest("alpha"), []byte("binary"))
	m := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
	if _, err := m.Install(ctx, "alpha"); err != nil {
		t.Fatalf("Install: %v", err)
	}

	// Simulate a fresh boot with alpha installed disabled.
	hooks2, _ := noOpenHooks(t)
	m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks2)
	list, err := m2.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.RestartRequired {
		t.Error("RestartRequired at boot = true")
	}
	for _, summary := range list.Plugins {
		if summary.ID == "alpha" && summary.Status != "disabled" {
			t.Errorf("alpha status = %q, want disabled", summary.Status)
		}
	}

	enabled, err := m2.SetEnabled(ctx, "alpha", true)
	if err != nil {
		t.Fatalf("SetEnabled true: %v", err)
	}
	if !enabled.Enabled || !enabled.RestartRequired {
		t.Errorf("SetEnabled true detail = %+v", enabled.Summary)
	}
	if enabled.Status != "stopped" {
		t.Errorf("status after enabling existing plugin = %q, want stopped", enabled.Status)
	}
	list, err = m2.List(ctx)
	if err != nil || !list.RestartRequired {
		t.Errorf("List after enable = restart %v err %v, want true", list.RestartRequired, err)
	}

	// Disabling back to the boot state clears the pending restart.
	disabled, err := m2.SetEnabled(ctx, "alpha", false)
	if err != nil {
		t.Fatalf("SetEnabled false: %v", err)
	}
	if disabled.Enabled || disabled.RestartRequired {
		t.Errorf("SetEnabled false detail = %+v", disabled.Summary)
	}
	if disabled.Status != "disabled" {
		t.Errorf("status after disable = %q, want disabled", disabled.Status)
	}

	if _, err := m2.SetEnabled(ctx, "missing", true); !errors.Is(err, pluginapi.ErrNotFound) {
		t.Errorf("SetEnabled missing = %v, want ErrNotFound", err)
	}
}

func ptr(value string) *string { return &value }

func TestUninstallIsAtomicTransaction(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	hooks, _ := noOpenHooks(t)
	ctx := context.Background()

	writePlugin(t, dir, "alpha", baseManifest("alpha"), []byte("binary"))
	m := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
	if _, err := m.Install(ctx, "alpha"); err != nil {
		t.Fatalf("Install alpha: %v", err)
	}
	if _, err := m.PutConfig(ctx, "alpha", map[string]*string{
		"endpoint": ptr("http://api.example"),
		"token":    ptr("secret"),
	}); err != nil {
		t.Fatalf("PutConfig alpha: %v", err)
	}

	// Simulate a failure on the plugin delete after the config delete succeeded:
	// the transaction must roll the config delete back too.
	if _, err := database.Write.ExecContext(ctx, `CREATE TRIGGER abort_plugin_delete BEFORE DELETE ON plugin WHEN OLD.id = 'alpha' BEGIN SELECT RAISE(ABORT, 'delete blocked'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	if err := m.Uninstall(ctx, "alpha"); err == nil {
		t.Fatal("Uninstall succeeded despite trigger, want error")
	}
	if _, err := m.readQ().GetPlugin(ctx, "alpha"); err != nil {
		t.Fatalf("plugin row gone after failed uninstall rollback: %v", err)
	}
	configRow, err := m.readQ().GetPluginConfig(ctx, "alpha")
	if err != nil {
		t.Fatalf("plugin_config row gone after failed uninstall rollback: %v", err)
	}
	var stored map[string]string
	if err := json.Unmarshal([]byte(configRow.ValuesJson), &stored); err != nil {
		t.Fatalf("stored config: %v", err)
	}
	if stored["endpoint"] != "http://api.example" || stored["token"] != "secret" {
		t.Errorf("stored config changed after rollback: %+v", stored)
	}

	if _, err := database.Write.ExecContext(ctx, `DROP TRIGGER abort_plugin_delete`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if err := m.Uninstall(ctx, "alpha"); err != nil {
		t.Fatalf("Uninstall alpha after dropping trigger: %v", err)
	}
	if _, err := m.readQ().GetPlugin(ctx, "alpha"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("plugin row after successful uninstall = %v, want sql.ErrNoRows", err)
	}
	if _, err := m.readQ().GetPluginConfig(ctx, "alpha"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("plugin_config row after successful uninstall = %v, want sql.ErrNoRows", err)
	}
}
