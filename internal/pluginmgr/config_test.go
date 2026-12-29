package pluginmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdb"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdbplugin"
)

func configFieldByName(t *testing.T, fields []pluginapi.ConfigField, name string) pluginapi.ConfigField {
	t.Helper()
	for _, field := range fields {
		if field.Name == name {
			return field
		}
	}
	t.Fatalf("config field %q not found in %+v", name, fields)
	return pluginapi.ConfigField{}
}

func fullConfigManifest(id string) map[string]any {
	manifest := baseManifest(id)
	manifest["config"] = []map[string]any{
		{"name": "endpoint", "label": "Endpoint", "type": "text", "required": true},
		{"name": "token", "label": "Token", "type": "secret", "required": false},
		{"name": "mode", "label": "Mode", "type": "select", "required": false,
			"options": []map[string]any{{"value": "fast", "label": "Fast"}, {"value": "slow", "label": "Slow"}}},
		{"name": "enabled", "label": "Enabled", "type": "bool", "required": false},
		{"name": "retries", "label": "Retries", "type": "number", "required": false},
		{"name": "langs", "label": "Languages", "type": "multi", "required": false,
			"options": []map[string]any{{"value": "en", "label": "English"}, {"value": "pt", "label": "Portuguese"}}},
	}
	return manifest
}

func TestExternalConfigPartialUpdateAndSecretRedaction(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	hooks, _ := noOpenHooks(t)
	ctx := context.Background()

	writePlugin(t, dir, "cfg", fullConfigManifest("cfg"), []byte("binary"))
	writePlugin(t, dir, "other", baseManifest("other"), []byte("binary"))
	m := newTestManager(t, Config{DB: database, Dir: dir}, hooks)

	if _, err := m.PutConfig(ctx, "cfg", map[string]*string{"endpoint": ptr("x")}); !errors.Is(err, pluginapi.ErrNotFound) {
		t.Fatalf("PutConfig on discovered plugin = %v, want ErrNotFound", err)
	}
	if _, err := m.Install(ctx, "cfg"); err != nil {
		t.Fatalf("Install: %v", err)
	}

	detail, err := m.PutConfig(ctx, "cfg", map[string]*string{
		"endpoint": ptr("http://api.example"),
		"token":    ptr("s3cr3t-value"),
		"mode":     ptr("fast"),
		"langs":    ptr("en,pt"),
	})
	if err != nil {
		t.Fatalf("PutConfig partial: %v", err)
	}
	if !detail.Configured {
		t.Error("Configured = false, want true with required endpoint set")
	}
	endpoint := configFieldByName(t, detail.ConfigFields, "endpoint")
	if !endpoint.Defined || endpoint.Source != "database" || endpoint.Value == nil || *endpoint.Value != "http://api.example" {
		t.Errorf("endpoint field = %+v", endpoint)
	}
	token := configFieldByName(t, detail.ConfigFields, "token")
	if !token.Defined || token.Source != "database" {
		t.Errorf("token metadata = %+v", token)
	}
	if token.Value != nil {
		t.Errorf("secret field leaked Value: %q", *token.Value)
	}
	mode := configFieldByName(t, detail.ConfigFields, "mode")
	if !mode.Defined || mode.Value == nil || *mode.Value != "fast" || len(mode.Options) != 2 {
		t.Errorf("mode field = %+v", mode)
	}
	langs := configFieldByName(t, detail.ConfigFields, "langs")
	if !langs.Defined || langs.Value == nil || *langs.Value != "en,pt" || len(langs.Options) != 2 {
		t.Errorf("langs field = %+v", langs)
	}
	for _, name := range []string{"enabled", "retries"} {
		field := configFieldByName(t, detail.ConfigFields, name)
		if field.Defined || field.Source != "" || field.Value != nil {
			t.Errorf("undefined field %s = %+v", name, field)
		}
	}
	// No field in the Detail JSON carries the secret value.
	encoded, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("s3cr3t-value")) {
		t.Errorf("Detail JSON leaked secret value: %s", encoded)
	}

	// Persisted values_json contains the stored secret (never returned by API).
	configRow, err := m.readQ().GetPluginConfig(ctx, "cfg")
	if err != nil {
		t.Fatalf("GetPluginConfig: %v", err)
	}
	var stored map[string]string
	if err := json.Unmarshal([]byte(configRow.ValuesJson), &stored); err != nil {
		t.Fatalf("stored values JSON: %v", err)
	}
	if stored["token"] != "s3cr3t-value" || stored["endpoint"] != "http://api.example" {
		t.Errorf("stored values = %+v", stored)
	}

	// Partial update with nil removes only that key.
	removed, err := m.PutConfig(ctx, "cfg", map[string]*string{"endpoint": nil})
	if err != nil {
		t.Fatalf("PutConfig remove: %v", err)
	}
	if removed.Configured {
		t.Error("Configured = true after removing required endpoint")
	}
	endpoint = configFieldByName(t, removed.ConfigFields, "endpoint")
	if endpoint.Defined || endpoint.Source != "" || endpoint.Value != nil {
		t.Errorf("endpoint after remove = %+v", endpoint)
	}
	token = configFieldByName(t, removed.ConfigFields, "token")
	if !token.Defined {
		t.Errorf("token unexpectedly undefined after removing endpoint: %+v", token)
	}

	// Unknown field is rejected as ErrInvalid.
	if _, err := m.PutConfig(ctx, "cfg", map[string]*string{"bogus": ptr("x")}); !errors.Is(err, pluginapi.ErrInvalid) {
		t.Errorf("PutConfig unknown field = %v, want ErrInvalid", err)
	}
	if _, err := m.PutConfig(ctx, "missing", map[string]*string{"endpoint": ptr("x")}); !errors.Is(err, pluginapi.ErrNotFound) {
		t.Errorf("PutConfig missing plugin = %v, want ErrNotFound", err)
	}

	// Config change alone does not require restart (after a fresh boot snapshot).
	hooks2, _ := noOpenHooks(t)
	m2 := newTestManager(t, Config{DB: database, Dir: dir}, hooks2)
	// cfg is installed disabled; boot snapshot equals current row.
	afterBootFromConfig, err := m2.PutConfig(ctx, "cfg", map[string]*string{"endpoint": ptr("http://new.example")})
	if err != nil {
		t.Fatalf("PutConfig after boot: %v", err)
	}
	// The earlier install in this same process is still part of m2's boot
	// snapshot only if m2 saw the row at boot; cfg row existed at m2 boot, so
	// only the config changed.
	if afterBootFromConfig.RestartRequired {
		t.Error("config-only change set RestartRequired = true")
	}
}

func TestExternalConfigSupplier(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	hooks, _ := noOpenHooks(t)
	ctx := context.Background()

	writePlugin(t, dir, "cfg", fullConfigManifest("cfg"), []byte("binary"))
	m := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
	if _, err := m.Install(ctx, "cfg"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := m.PutConfig(ctx, "cfg", map[string]*string{
		"endpoint": ptr("http://api.example"),
		"token":    ptr("s3cr3t-value"),
		"mode":     ptr("fast"),
	}); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	row, err := m.readQ().GetPlugin(ctx, "cfg")
	if err != nil {
		t.Fatalf("GetPlugin: %v", err)
	}
	manifest, ok := m.storedManifest(row)
	if !ok {
		t.Fatal("stored manifest invalid")
	}

	withSecrets := m.externalConfigSupplier("cfg", manifest.Config, true)
	raw := withSecrets()
	var object map[string]string
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("supplier JSON %s: %v", raw, err)
	}
	if len(object) != len(manifest.Config) {
		t.Errorf("supplier with secrets keys = %v, want all declared fields", object)
	}
	if object["endpoint"] != "http://api.example" || object["token"] != "s3cr3t-value" || object["mode"] != "fast" {
		t.Errorf("supplier values = %+v", object)
	}
	for _, name := range []string{"enabled", "retries", "langs"} {
		if _, exists := object[name]; !exists {
			t.Errorf("supplier omitted declared non-secret field %q", name)
		}
	}

	// Without the secrets permission, secret fields are omitted entirely while
	// non-secret fields remain present.
	withoutSecrets := m.externalConfigSupplier("cfg", manifest.Config, false)
	raw = withoutSecrets()
	var filtered map[string]string
	if err := json.Unmarshal(raw, &filtered); err != nil {
		t.Fatalf("supplier JSON %s: %v", raw, err)
	}
	if _, exists := filtered["token"]; exists {
		t.Errorf("supplier without secrets permission included secret field: %v", filtered)
	}
	if filtered["endpoint"] != "http://api.example" {
		t.Errorf("non-secret field missing without secrets permission: %v", filtered)
	}
	if len(filtered) != len(manifest.Config)-1 {
		t.Errorf("filtered keys = %v, want all non-secret fields", filtered)
	}

	// Live config: the same supplier closure sees updates without rebuilding.
	if _, err := m.PutConfig(ctx, "cfg", map[string]*string{
		"endpoint": ptr("http://live.example"),
		"token":    ptr("live-secret"),
	}); err != nil {
		t.Fatalf("PutConfig live: %v", err)
	}
	raw = withSecrets()
	var live map[string]string
	if err := json.Unmarshal(raw, &live); err != nil {
		t.Fatalf("supplier live JSON %s: %v", raw, err)
	}
	if live["endpoint"] != "http://live.example" || live["token"] != "live-secret" {
		t.Errorf("supplier did not read updated config: %+v", live)
	}

	// Missing plugin_config still returns declared fields with empty values.
	missingWithSecrets := m.externalConfigSupplier("no-config", manifest.Config, true)
	if err := json.Unmarshal(missingWithSecrets(), &object); err != nil {
		t.Fatalf("supplier missing config: %v", err)
	}
	if len(object) != len(manifest.Config) || object["endpoint"] != "" || object["token"] != "" {
		t.Errorf("supplier missing config object = %+v", object)
	}
	missingWithoutSecrets := m.externalConfigSupplier("no-config", manifest.Config, false)
	if err := json.Unmarshal(missingWithoutSecrets(), &filtered); err != nil {
		t.Fatalf("supplier missing config filtered: %v", err)
	}
	if _, exists := filtered["token"]; exists {
		t.Errorf("supplier missing config without secrets permission leaked key: %+v", filtered)
	}
}

func TestBuiltinSeedingAndConfig(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	hooks, _ := noOpenHooks(t)
	ctx := context.Background()
	descriptor := tmdb.NovoDescriptorIntegracao()

	m := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.2.3"}, hooks)

	row, err := m.readQ().GetPlugin(ctx, "tmdb")
	if err != nil {
		t.Fatalf("GetPlugin tmdb: %v", err)
	}
	if row.ID != "tmdb" || row.Name != "TMDB" || row.Description != descriptor.Descricao() {
		t.Errorf("tmdb row metadata = %+v", row)
	}
	if row.Version != "1.2.3" || row.Protocol != 1 || row.Builtin != 1 || row.Enabled != 0 {
		t.Errorf("tmdb row fields = %+v", row)
	}
	if row.BinaryPath != "" || row.BinarySha256 != "" {
		t.Errorf("tmdb row binary fields = %q %q", row.BinaryPath, row.BinarySha256)
	}
	var embedded manifest
	if err := json.Unmarshal([]byte(row.ManifestJson), &embedded); err != nil {
		t.Fatalf("manifest_json decode: %v", err)
	}
	if embedded.Schema != 1 || embedded.ID != "tmdb" || embedded.Protocol != 1 ||
		embedded.Name != descriptor.Nome() || embedded.Version != "1.2.3" || embedded.Binary != "" {
		t.Errorf("embedded tmdb manifest = %+v", embedded)
	}
	canonical, err := embedded.canonicalJSON()
	if err != nil || canonical != row.ManifestJson {
		t.Errorf("tmdb manifest_json not canonical: err=%v json=%s", err, row.ManifestJson)
	}
	if len(embedded.Config) != 2 || embedded.Config[0].Name != "token" || embedded.Config[0].Type != "secret" ||
		embedded.Config[1].Name != "api_key" || embedded.Config[1].Type != "secret" {
		t.Errorf("embedded tmdb config = %+v", embedded.Config)
	}
	if len(embedded.Permissions) != 2 || embedded.Permissions[0].Name != "network" || embedded.Permissions[1].Name != "secrets" {
		t.Errorf("embedded tmdb permissions = %+v", embedded.Permissions)
	}
	gotCaps := decodeCapabilities(row.CapabilitiesJson)
	if strings.Join(gotCaps, ",") != strings.Join(tmdbplugin.Capabilities(), ",") {
		t.Errorf("tmdb capabilities = %v, want %v", gotCaps, tmdbplugin.Capabilities())
	}
	perms := decodePermissions(row.PermissionsJson)
	if len(perms) != 2 {
		t.Fatalf("tmdb permissions = %+v", perms)
	}
	for _, p := range perms {
		if !p.Granted || (p.Name != "network" && p.Name != "secrets") {
			t.Errorf("tmdb permission = %+v", p)
		}
	}

	detail, err := m.Get(ctx, "tmdb")
	if err != nil {
		t.Fatalf("Get tmdb: %v", err)
	}
	if !detail.Builtin || !detail.Installed || detail.Enabled || detail.Status != "disabled" {
		t.Errorf("tmdb detail summary = %+v", detail.Summary)
	}
	if detail.Configured {
		t.Error("tmdb configured = true with no credential")
	}
	if len(detail.ConfigFields) != 2 {
		t.Fatalf("tmdb config fields = %+v", detail.ConfigFields)
	}
	for _, field := range detail.ConfigFields {
		if field.Type != "secret" || field.Required {
			t.Errorf("tmdb field metadata = %+v", field)
		}
		if field.Defined || field.Source != "" || field.Value != nil {
			t.Errorf("unconfigured tmdb field = %+v", field)
		}
	}

	// PutConfig writes partial values into integration_config.
	saved, err := m.PutConfig(ctx, "tmdb", map[string]*string{
		"token":   ptr("db-token"),
		"api_key": ptr("db-key"),
	})
	if err != nil {
		t.Fatalf("PutConfig tmdb: %v", err)
	}
	if !saved.Configured {
		t.Error("tmdb configured = false after saving credentials")
	}
	if saved.RestartRequired {
		t.Error("config change set RestartRequired = true")
	}
	tokenField := configFieldByName(t, saved.ConfigFields, "token")
	if !tokenField.Defined || tokenField.Source != "database" || tokenField.Value != nil {
		t.Errorf("tmdb token field = %+v", tokenField)
	}
	apiKeyField := configFieldByName(t, saved.ConfigFields, "api_key")
	if !apiKeyField.Defined || apiKeyField.Source != "database" || apiKeyField.Value != nil {
		t.Errorf("tmdb api_key field = %+v", apiKeyField)
	}
	integrationRow, err := m.readQ().ObterIntegrationConfig(ctx, "tmdb")
	if err != nil {
		t.Fatalf("ObterIntegrationConfig: %v", err)
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(integrationRow.ValuesJson), &values); err != nil {
		t.Fatalf("integration values: %v", err)
	}
	if values["token"] != "db-token" || values["api_key"] != "db-key" {
		t.Errorf("integration values = %+v", values)
	}

	// Live supplier returns the tmdbplugin.Config shape on each call.
	supplier := m.builtinConfigSupplier()
	var supplierConfig map[string]string
	if err := json.Unmarshal(supplier(), &supplierConfig); err != nil {
		t.Fatalf("builtin supplier JSON: %v", err)
	}
	if len(supplierConfig) != 2 || supplierConfig["token"] != "db-token" || supplierConfig["api_key"] != "db-key" {
		t.Errorf("builtin supplier = %+v", supplierConfig)
	}
	if _, err := m.PutConfig(ctx, "tmdb", map[string]*string{"token": ptr("db-token-2")}); err != nil {
		t.Fatalf("PutConfig tmdb update: %v", err)
	}
	if err := json.Unmarshal(supplier(), &supplierConfig); err != nil {
		t.Fatalf("builtin supplier JSON live: %v", err)
	}
	if supplierConfig["token"] != "db-token-2" || supplierConfig["api_key"] != "db-key" {
		t.Errorf("builtin supplier live = %+v", supplierConfig)
	}

	// nil removes a key; api_key remains; Configured still true.
	removed, err := m.PutConfig(ctx, "tmdb", map[string]*string{"token": nil})
	if err != nil {
		t.Fatalf("PutConfig tmdb remove: %v", err)
	}
	tokenField = configFieldByName(t, removed.ConfigFields, "token")
	if tokenField.Defined || tokenField.Source != "" {
		t.Errorf("tmdb token after remove = %+v", tokenField)
	}
	apiKeyField = configFieldByName(t, removed.ConfigFields, "api_key")
	if !apiKeyField.Defined {
		t.Errorf("tmdb api_key unexpectedly undefined: %+v", apiKeyField)
	}
	integrationRow, err = m.readQ().ObterIntegrationConfig(ctx, "tmdb")
	if err != nil {
		t.Fatalf("ObterIntegrationConfig after remove: %v", err)
	}
	values = nil
	if err := json.Unmarshal([]byte(integrationRow.ValuesJson), &values); err != nil {
		t.Fatalf("integration values after remove: %v", err)
	}
	if _, exists := values["token"]; exists || values["api_key"] != "db-key" {
		t.Errorf("integration values after remove = %+v", values)
	}

	if _, err := m.PutConfig(ctx, "tmdb", map[string]*string{"bogus": ptr("x")}); !errors.Is(err, pluginapi.ErrInvalid) {
		t.Errorf("PutConfig tmdb unknown field = %v, want ErrInvalid", err)
	}
	if _, err := m.PutConfig(ctx, "tmdb", map[string]*string{"api_key": nil}); err != nil {
		t.Fatalf("PutConfig tmdb remove api_key: %v", err)
	}
	unconfigured, err := m.Get(ctx, "tmdb")
	if err != nil {
		t.Fatalf("Get tmdb unconfigured: %v", err)
	}
	if unconfigured.Configured {
		t.Error("tmdb configured = true after removing both credentials")
	}
}

func TestBuiltinEnvPrecedence(t *testing.T) {
	database := newTestDB(t)
	dir := t.TempDir()
	hooks, _ := noOpenHooks(t)
	ctx := context.Background()
	m := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.0.0"}, hooks)

	if _, err := m.PutConfig(ctx, "tmdb", map[string]*string{
		"token":   ptr("db-token"),
		"api_key": ptr("db-key"),
	}); err != nil {
		t.Fatalf("PutConfig tmdb: %v", err)
	}
	t.Setenv("MYMEDIADB_TMDB_TOKEN", "env-token")

	detail, err := m.Get(ctx, "tmdb")
	if err != nil {
		t.Fatalf("Get tmdb: %v", err)
	}
	tokenField := configFieldByName(t, detail.ConfigFields, "token")
	if !tokenField.Defined || tokenField.Source != "env" || !tokenField.OverriddenByEnv {
		t.Errorf("token with env override = %+v", tokenField)
	}
	if tokenField.Value != nil {
		t.Errorf("secret env value leaked: %q", *tokenField.Value)
	}
	apiKeyField := configFieldByName(t, detail.ConfigFields, "api_key")
	if !apiKeyField.Defined || apiKeyField.Source != "database" || apiKeyField.OverriddenByEnv {
		t.Errorf("api_key field = %+v", apiKeyField)
	}
	var supplierConfig tmdbplugin.Config
	if err := json.Unmarshal(m.builtinConfigSupplier()(), &supplierConfig); err != nil {
		t.Fatalf("builtin supplier JSON: %v", err)
	}
	if supplierConfig.Token != "env-token" || supplierConfig.APIKey != "db-key" {
		t.Errorf("builtin supplier config = %+v", supplierConfig)
	}
}

func TestBuiltinLegacyFlagAndAuthoritativeRow(t *testing.T) {
	t.Run("legacy flag seeds enabled only when absent", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		ctx := context.Background()
		host := &stubHost{name: "tmdb", caps: tmdbplugin.Capabilities(), status: plugin.Status{State: plugin.StateRunning}}
		openCalls := 0
		hooks := managerHooks{
			open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
				openCalls++
				if opts.Path != "/host/mymediadb" {
					t.Errorf("builtin open path = %q, want /host/mymediadb", opts.Path)
				}
				if len(opts.Args) != 2 || opts.Args[0] != "plugin" || opts.Args[1] != "tmdb" {
					t.Errorf("builtin open args = %v, want [plugin tmdb]", opts.Args)
				}
				if opts.CallTimeout != pluginCallTimeout {
					t.Errorf("builtin call timeout = %v, want %v", opts.CallTimeout, pluginCallTimeout)
				}
				return host, nil
			},
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       func(string, ...any) {},
		}
		m := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.0.0", LegacyTMDBPlugin: true}, hooks)
		if openCalls != 1 {
			t.Fatalf("builtin open calls = %d, want 1", openCalls)
		}
		row, err := m.readQ().GetPlugin(ctx, "tmdb")
		if err != nil {
			t.Fatalf("GetPlugin tmdb: %v", err)
		}
		if row.Enabled != 1 || row.Builtin != 1 {
			t.Errorf("seeded tmdb row = %+v", row)
		}
		detail, err := m.Get(ctx, "tmdb")
		if err != nil {
			t.Fatalf("Get tmdb: %v", err)
		}
		if !detail.Enabled || detail.Status != "running" {
			t.Errorf("tmdb detail = %+v", detail.Summary)
		}
		if _, err := m.SetEnabled(ctx, "tmdb", false); err != nil {
			t.Fatalf("SetEnabled tmdb false: %v", err)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}

		hooksNoOpen := managerHooks{
			open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
				t.Errorf("unexpected open after existing row disabled: %s", opts.Path)
				return nil, errors.New("unexpected open")
			},
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       func(string, ...any) {},
		}
		m2 := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.0.0", LegacyTMDBPlugin: true}, hooksNoOpen)
		row, err = m2.readQ().GetPlugin(ctx, "tmdb")
		if err != nil {
			t.Fatalf("GetPlugin tmdb after re-boot: %v", err)
		}
		if row.Enabled != 0 {
			t.Errorf("LegacyTMDBPlugin overwrote existing enabled state: %+v", row)
		}
	})

	t.Run("existing row is authoritative", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		ctx := context.Background()
		if _, err := sqlcgen.New(database.Write).UpsertPlugin(ctx, sqlcgen.UpsertPluginParams{
			ID:               "tmdb",
			Name:             "Custom",
			Description:      "custom description",
			Version:          "custom-version",
			Protocol:         1,
			ManifestJson:     "{}",
			BinaryPath:       "",
			BinarySha256:     "",
			CapabilitiesJson: "[]",
			PermissionsJson:  "[]",
			Enabled:          0,
			Builtin:          1,
		}); err != nil {
			t.Fatalf("pre-insert tmdb row: %v", err)
		}
		hooks, logs := noOpenHooks(t)
		m := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.0.0", LegacyTMDBPlugin: true}, hooks)
		row, err := m.readQ().GetPlugin(ctx, "tmdb")
		if err != nil {
			t.Fatalf("GetPlugin tmdb: %v", err)
		}
		if row.Name != "Custom" || row.Version != "custom-version" || row.Enabled != 0 {
			t.Errorf("New overwrote existing tmdb row: %+v", row)
		}
		if strings.Contains(logs.all(), "failed to start") {
			t.Errorf("disabled builtin row should not boot: %s", logs.all())
		}
	})
}
