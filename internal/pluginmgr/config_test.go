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
	"github.com/rafaelvieiras/my-media-db/internal/provider/fanartplugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider/fanarttv"
	"github.com/rafaelvieiras/my-media-db/internal/provider/imvdbplugin"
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
	database := newEmptyTestDB(t)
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
	if row.Version != "1.2.3" || row.Protocol != 1 || row.Builtin != 1 || row.Enabled != 1 {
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
	if !detail.Builtin || !detail.Installed || !detail.Enabled || detail.Status != "error" {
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
	supplier := m.builtinConfigSupplier("tmdb")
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
	database := newEmptyTestDB(t)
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
	if err := json.Unmarshal(m.builtinConfigSupplier("tmdb")(), &supplierConfig); err != nil {
		t.Fatalf("builtin supplier JSON: %v", err)
	}
	if supplierConfig.Token != "env-token" || supplierConfig.APIKey != "db-key" {
		t.Errorf("builtin supplier config = %+v", supplierConfig)
	}

	if _, err := m.PutConfig(ctx, "fanarttv", map[string]*string{
		"api_key": ptr("db-fanart"),
		"tipos":   ptr("movie,tv"),
	}); err != nil {
		t.Fatalf("PutConfig fanarttv: %v", err)
	}
	t.Setenv("MYMEDIADB_FANARTTV_API_KEY", "env-fanart")
	fanartDetail, err := m.Get(ctx, "fanarttv")
	if err != nil {
		t.Fatalf("Get fanarttv: %v", err)
	}
	fanartKey := configFieldByName(t, fanartDetail.ConfigFields, "api_key")
	if !fanartKey.Defined || fanartKey.Source != "env" || !fanartKey.OverriddenByEnv || fanartKey.Value != nil {
		t.Errorf("fanarttv api_key with env override = %+v", fanartKey)
	}
	var fanartSupplier map[string]string
	if err := json.Unmarshal(m.builtinConfigSupplier("fanarttv")(), &fanartSupplier); err != nil {
		t.Fatalf("fanarttv supplier JSON: %v", err)
	}
	if fanartSupplier["api_key"] != "env-fanart" || fanartSupplier["tipos"] != "movie,tv" {
		t.Errorf("fanarttv supplier config = %+v", fanartSupplier)
	}
}

func TestBuiltinSeedsEnabledAndDatabaseIsAuthoritative(t *testing.T) {
	t.Run("fresh database enables all builtins and boots one host each", func(t *testing.T) {
		database := newEmptyTestDB(t)
		dir := t.TempDir()
		ctx := context.Background()
		var opened []string
		hooks := managerHooks{
			open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
				if opts.Path != "/host/mymediadb" {
					t.Errorf("builtin open path = %q, want /host/mymediadb", opts.Path)
				}
				if len(opts.Args) != 2 || opts.Args[0] != "plugin" {
					t.Errorf("builtin open args = %v, want [plugin id]", opts.Args)
				}
				id := opts.Args[1]
				opened = append(opened, id)
				if opts.CallTimeout != pluginCallTimeout {
					t.Errorf("builtin call timeout = %v, want %v", opts.CallTimeout, pluginCallTimeout)
				}
				var caps []string
				switch id {
				case "tmdb":
					caps = tmdbplugin.Capabilities()
				case "fanarttv":
					caps = fanartplugin.Capabilities()
				case "imvdb":
					caps = imvdbplugin.Capabilities()
				default:
					t.Fatalf("unexpected builtin id %q", id)
				}
				return &stubHost{name: id, caps: caps, status: plugin.Status{State: plugin.StateRunning}}, nil
			},
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       func(string, ...any) {},
		}
		m := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.0.0"}, hooks)
		if strings.Join(opened, ",") != "tmdb,fanarttv,imvdb" {
			t.Fatalf("builtin open order = %v, want [tmdb fanarttv imvdb]", opened)
		}
		for _, id := range []string{"tmdb", "fanarttv", "imvdb"} {
			row, err := m.readQ().GetPlugin(ctx, id)
			if err != nil {
				t.Fatalf("GetPlugin %s: %v", id, err)
			}
			if row.Enabled != 1 || row.Builtin != 1 {
				t.Errorf("seeded %s row = %+v", id, row)
			}
			detail, err := m.Get(ctx, id)
			if err != nil {
				t.Fatalf("Get %s: %v", id, err)
			}
			if !detail.Enabled || detail.Status != "running" {
				t.Errorf("%s detail = %+v", id, detail.Summary)
			}
		}
		providers := m.Providers()
		if len(providers) != 3 || providers[0].Nome() != "tmdb" || providers[1].Nome() != "fanarttv" || providers[2].Nome() != "imvdb" {
			t.Errorf("Providers order = %v, want [tmdb fanarttv imvdb]", providers)
		}
		if _, err := m.SetEnabled(ctx, "tmdb", false); err != nil {
			t.Fatalf("SetEnabled tmdb false: %v", err)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("v0.36 default-disabled tmdb row is enabled once on upgrade", func(t *testing.T) {
		database := newEmptyTestDB(t)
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
		if _, err := sqlcgen.New(database.Write).UpsertIntegrationConfig(ctx, sqlcgen.UpsertIntegrationConfigParams{
			Slug:       "tmdb",
			ValuesJson: `{"token":"keep-token"}`,
		}); err != nil {
			t.Fatalf("pre-insert integration config: %v", err)
		}
		hooks := managerHooks{
			open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
				id := opts.Args[1]
				caps := tmdbplugin.Capabilities()
				if id == "fanarttv" {
					caps = fanartplugin.Capabilities()
				}
				return &stubHost{name: id, caps: caps, status: plugin.Status{State: plugin.StateRunning}}, nil
			},
			executable: func() (string, error) { return "/host/mymediadb", nil },
			logf:       func(string, ...any) {},
		}
		m := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.0.0"}, hooks)
		for _, id := range []string{"tmdb", "fanarttv", "imvdb"} {
			row, err := m.readQ().GetPlugin(ctx, id)
			if err != nil {
				t.Fatalf("GetPlugin %s: %v", id, err)
			}
			if row.Enabled != 1 {
				t.Errorf("%s enabled = %d, want 1 after upgrade", id, row.Enabled)
			}
		}
		tmdbRow, err := m.readQ().GetPlugin(ctx, "tmdb")
		if err != nil {
			t.Fatalf("GetPlugin tmdb: %v", err)
		}
		if tmdbRow.Name != "TMDB" || tmdbRow.Version != "1.0.0" {
			t.Errorf("stale builtin metadata not refreshed: %+v", tmdbRow)
		}
		configRow, err := m.readQ().ObterIntegrationConfig(ctx, "tmdb")
		if err != nil || !strings.Contains(configRow.ValuesJson, "keep-token") {
			t.Errorf("tmdb config changed on upgrade: err=%v json=%s", err, configRow.ValuesJson)
		}
	})

	t.Run("post-upgrade disabled tmdb row stays disabled", func(t *testing.T) {
		database := newTestDB(t) // pre-seeds both builtin rows disabled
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
		if _, err := sqlcgen.New(database.Write).UpsertIntegrationConfig(ctx, sqlcgen.UpsertIntegrationConfigParams{
			Slug:       "tmdb",
			ValuesJson: `{"token":"keep-token"}`,
		}); err != nil {
			t.Fatalf("pre-insert integration config: %v", err)
		}
		hooks, logs := noOpenHooks(t)
		m := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.0.0"}, hooks)
		row, err := m.readQ().GetPlugin(ctx, "tmdb")
		if err != nil {
			t.Fatalf("GetPlugin tmdb: %v", err)
		}
		if row.Enabled != 0 {
			t.Errorf("existing disabled state overwritten: %+v", row)
		}
		if row.Name != "TMDB" || row.Version != "1.0.0" {
			t.Errorf("stale builtin metadata not refreshed: %+v", row)
		}
		if strings.Contains(logs.all(), `plugin "tmdb"`) {
			t.Errorf("disabled builtin tmdb should not boot: %s", logs.all())
		}
	})
}

func TestBuiltinFanartSeedingAndConfig(t *testing.T) {
	database := newEmptyTestDB(t)
	dir := t.TempDir()
	hooks, _ := noOpenHooks(t)
	ctx := context.Background()
	descriptor := fanarttv.NovoDescriptorIntegracao()
	m := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.2.3"}, hooks)

	row, err := m.readQ().GetPlugin(ctx, "fanarttv")
	if err != nil {
		t.Fatalf("GetPlugin fanarttv: %v", err)
	}
	if row.ID != "fanarttv" || row.Name != descriptor.Nome() || row.Enabled != 1 || row.Builtin != 1 {
		t.Errorf("fanarttv row = %+v", row)
	}
	wantCaps := fanartplugin.Capabilities()
	if got := decodeCapabilities(row.CapabilitiesJson); strings.Join(got, ",") != strings.Join(wantCaps, ",") {
		t.Errorf("fanarttv capabilities = %v, want %v", got, wantCaps)
	}
	var embedded manifest
	if err := json.Unmarshal([]byte(row.ManifestJson), &embedded); err != nil {
		t.Fatalf("manifest_json decode: %v", err)
	}
	if len(embedded.Config) != 2 || embedded.Config[0].Name != "api_key" ||
		embedded.Config[0].Type != "secret" || embedded.Config[1].Name != "tipos" ||
		embedded.Config[1].Type != "multi" || len(embedded.Config[1].Options) != 3 {
		t.Errorf("embedded fanarttv config = %+v", embedded.Config)
	}

	detail, err := m.Get(ctx, "fanarttv")
	if err != nil {
		t.Fatalf("Get fanarttv: %v", err)
	}
	if detail.Configured {
		t.Error("fanarttv configured = true with no credential")
	}
	if len(detail.ConfigFields) != 2 {
		t.Fatalf("fanarttv config fields = %+v", detail.ConfigFields)
	}

	saved, err := m.PutConfig(ctx, "fanarttv", map[string]*string{
		"api_key": ptr("fanart-key"),
		"tipos":   ptr("movie,tv"),
	})
	if err != nil {
		t.Fatalf("PutConfig fanarttv: %v", err)
	}
	if !saved.Configured {
		t.Error("fanarttv configured = false after saving api_key")
	}
	keyField := configFieldByName(t, saved.ConfigFields, "api_key")
	if !keyField.Defined || keyField.Source != "database" || keyField.Value != nil {
		t.Errorf("fanarttv api_key field = %+v", keyField)
	}
	tiposField := configFieldByName(t, saved.ConfigFields, "tipos")
	if !tiposField.Defined || tiposField.Value == nil || *tiposField.Value != "movie,tv" || len(tiposField.Options) != 3 {
		t.Errorf("fanarttv tipos field = %+v", tiposField)
	}
	integrationRow, err := m.readQ().ObterIntegrationConfig(ctx, "fanarttv")
	if err != nil {
		t.Fatalf("ObterIntegrationConfig fanarttv: %v", err)
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(integrationRow.ValuesJson), &values); err != nil {
		t.Fatalf("fanarttv integration values: %v", err)
	}
	if values["api_key"] != "fanart-key" || values["tipos"] != "movie,tv" {
		t.Errorf("fanarttv integration values = %+v", values)
	}
	var supplierConfig map[string]string
	if err := json.Unmarshal(m.builtinConfigSupplier("fanarttv")(), &supplierConfig); err != nil {
		t.Fatalf("fanarttv supplier JSON: %v", err)
	}
	if len(supplierConfig) != 2 || supplierConfig["api_key"] != "fanart-key" || supplierConfig["tipos"] != "movie,tv" {
		t.Errorf("fanarttv supplier = %+v", supplierConfig)
	}
	if _, err := m.PutConfig(ctx, "fanarttv", map[string]*string{"bogus": ptr("x")}); !errors.Is(err, pluginapi.ErrInvalid) {
		t.Errorf("PutConfig fanarttv unknown field = %v, want ErrInvalid", err)
	}
}

func TestBuiltinMetadataRefreshPreservesEnabledAndConfig(t *testing.T) {
	for _, enabled := range []int64{0, 1} {
		name := "preserves enabled=false"
		if enabled == 1 {
			name = "preserves enabled=true"
		}
		t.Run(name, func(t *testing.T) {
			database := newTestDB(t)
			dir := t.TempDir()
			ctx := context.Background()
			if _, err := sqlcgen.New(database.Write).UpsertPlugin(ctx, sqlcgen.UpsertPluginParams{
				ID:               "tmdb",
				Name:             "Old TMDB",
				Description:      "old description",
				Version:          "0.0.1",
				Protocol:         1,
				ManifestJson:     `{"schema":1,"id":"tmdb"}`,
				BinaryPath:       "",
				BinarySha256:     "",
				CapabilitiesJson: `["collection"]`,
				PermissionsJson:  `[]`,
				Enabled:          enabled,
				Builtin:          1,
			}); err != nil {
				t.Fatalf("pre-insert tmdb row: %v", err)
			}
			if _, err := sqlcgen.New(database.Write).UpsertIntegrationConfig(ctx, sqlcgen.UpsertIntegrationConfigParams{
				Slug:       "tmdb",
				ValuesJson: `{"token":"stored-token","api_key":"stored-key"}`,
			}); err != nil {
				t.Fatalf("pre-insert integration config: %v", err)
			}
			before, err := sqlcgen.New(database.Read).GetPlugin(ctx, "tmdb")
			if err != nil {
				t.Fatalf("GetPlugin before: %v", err)
			}

			var host *stubHost
			if enabled == 1 {
				host = &stubHost{name: "tmdb", caps: tmdbplugin.Capabilities(), status: plugin.Status{State: plugin.StateRunning}}
			}
			hooks := managerHooks{
				open: func(ctx context.Context, opts pluginhost.Options) (pluginhost.Host, error) {
					id := opts.Args[1]
					if id == "fanarttv" {
						return &stubHost{name: "fanarttv", caps: fanartplugin.Capabilities(), status: plugin.Status{State: plugin.StateRunning}}, nil
					}
					if host == nil {
						return nil, errors.New("unexpected host open for disabled builtin")
					}
					return host, nil
				},
				executable: func() (string, error) { return "/host/mymediadb", nil },
				logf:       func(string, ...any) {},
			}
			m := newTestManager(t, Config{DB: database, Dir: dir, Version: "2.5.0"}, hooks)
			row, err := m.readQ().GetPlugin(ctx, "tmdb")
			if err != nil {
				t.Fatalf("GetPlugin tmdb: %v", err)
			}
			descriptor := tmdb.NovoDescriptorIntegracao()
			if row.Name != descriptor.Nome() || row.Description != descriptor.Descricao() || row.Version != "2.5.0" {
				t.Errorf("refreshed metadata = %+v", row)
			}
			wantBuiltinManifest, err := builtinManifest("tmdb", "2.5.0")
			if err != nil {
				t.Fatalf("builtinManifest: %v", err)
			}
			wantManifest, err := wantBuiltinManifest.canonicalJSON()
			if err != nil {
				t.Fatalf("canonical manifest: %v", err)
			}
			if row.ManifestJson != wantManifest {
				t.Errorf("manifest_json not refreshed:\ngot:  %s\nwant: %s", row.ManifestJson, wantManifest)
			}
			wantCaps := tmdbplugin.Capabilities()
			if got := decodeCapabilities(row.CapabilitiesJson); strings.Join(got, ",") != strings.Join(wantCaps, ",") {
				t.Errorf("capabilities_json = %v, want %v", got, wantCaps)
			}
			perms := decodePermissions(row.PermissionsJson)
			if len(perms) != 2 {
				t.Fatalf("permissions_json = %+v, want network+secrets", perms)
			}
			for _, perm := range perms {
				if !perm.Granted || (perm.Name != permissionNetwork && perm.Name != permissionSecrets) {
					t.Errorf("refreshed permission = %+v", perm)
				}
			}
			if row.Enabled != enabled {
				t.Errorf("enabled = %d, want %d after refresh", row.Enabled, enabled)
			}
			if row.InstalledAt != before.InstalledAt {
				t.Errorf("installed_at changed: %q -> %q", before.InstalledAt, row.InstalledAt)
			}
			configRow, err := m.readQ().ObterIntegrationConfig(ctx, "tmdb")
			if err != nil {
				t.Fatalf("ObterIntegrationConfig: %v", err)
			}
			var stored map[string]string
			if err := json.Unmarshal([]byte(configRow.ValuesJson), &stored); err != nil {
				t.Fatalf("stored config: %v", err)
			}
			if stored["token"] != "stored-token" || stored["api_key"] != "stored-key" {
				t.Errorf("config changed during refresh: %+v", stored)
			}
		})
	}

	t.Run("identical metadata skips the write", func(t *testing.T) {
		database := newEmptyTestDB(t)
		dir := t.TempDir()
		ctx := context.Background()
		hooks, _ := noOpenHooks(t)
		m := newTestManager(t, Config{DB: database, Dir: dir, Version: "1.0.0"}, hooks)
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		// A trigger that rejects any plugin update proves the identical seed
		// does not issue a pointless write.
		if _, err := database.Write.ExecContext(ctx, `CREATE TRIGGER abort_plugin_update BEFORE UPDATE ON plugin WHEN OLD.id = 'tmdb' BEGIN SELECT RAISE(ABORT, 'unexpected plugin write'); END`); err != nil {
			t.Fatalf("create trigger: %v", err)
		}
		hooks2, _ := noOpenHooks(t)
		m2, err := newManager(ctx, Config{DB: database, Dir: dir, Version: "1.0.0"}, hooks2)
		if err != nil {
			t.Fatalf("newManager with identical metadata wrote to plugin table: %v", err)
		}
		if err := m2.Close(); err != nil {
			t.Fatalf("Close m2: %v", err)
		}
	})
}

func TestPutConfigTransactionsRollbackOnError(t *testing.T) {
	t.Run("external config preserves previous values when upsert fails", func(t *testing.T) {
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
			"endpoint": ptr("http://old.example"),
			"token":    ptr("old-secret"),
		}); err != nil {
			t.Fatalf("PutConfig seed: %v", err)
		}
		if _, err := database.Write.ExecContext(ctx, `CREATE TRIGGER abort_plugin_config_update BEFORE UPDATE ON plugin_config WHEN OLD.plugin_id = 'cfg' BEGIN SELECT RAISE(ABORT, 'config write blocked'); END`); err != nil {
			t.Fatalf("create trigger: %v", err)
		}
		if _, err := m.PutConfig(ctx, "cfg", map[string]*string{"endpoint": ptr("http://new.example")}); err == nil {
			t.Fatal("PutConfig succeeded despite trigger, want error")
		}
		configRow, err := m.readQ().GetPluginConfig(ctx, "cfg")
		if err != nil {
			t.Fatalf("GetPluginConfig after failed write: %v", err)
		}
		var stored map[string]string
		if err := json.Unmarshal([]byte(configRow.ValuesJson), &stored); err != nil {
			t.Fatalf("stored values: %v", err)
		}
		if stored["endpoint"] != "http://old.example" || stored["token"] != "old-secret" {
			t.Errorf("config changed after failed transaction: %+v", stored)
		}
		if _, err := database.Write.ExecContext(ctx, `DROP TRIGGER abort_plugin_config_update`); err != nil {
			t.Fatalf("drop trigger: %v", err)
		}
		if _, err := m.PutConfig(ctx, "cfg", map[string]*string{"endpoint": ptr("http://new.example")}); err != nil {
			t.Fatalf("PutConfig after dropping trigger: %v", err)
		}
		configRow, err = m.readQ().GetPluginConfig(ctx, "cfg")
		if err != nil {
			t.Fatalf("GetPluginConfig after successful write: %v", err)
		}
		stored = nil
		if err := json.Unmarshal([]byte(configRow.ValuesJson), &stored); err != nil {
			t.Fatalf("stored values after success: %v", err)
		}
		if stored["endpoint"] != "http://new.example" || stored["token"] != "old-secret" {
			t.Errorf("config after successful merge = %+v", stored)
		}
	})

	t.Run("builtin config preserves previous values when upsert fails", func(t *testing.T) {
		database := newTestDB(t)
		dir := t.TempDir()
		hooks, _ := noOpenHooks(t)
		ctx := context.Background()
		m := newTestManager(t, Config{DB: database, Dir: dir}, hooks)
		if _, err := m.PutConfig(ctx, "tmdb", map[string]*string{
			"token":   ptr("old-token"),
			"api_key": ptr("old-key"),
		}); err != nil {
			t.Fatalf("PutConfig seed: %v", err)
		}
		if _, err := database.Write.ExecContext(ctx, `CREATE TRIGGER abort_integration_config_update BEFORE UPDATE ON integration_config WHEN OLD.slug = 'tmdb' BEGIN SELECT RAISE(ABORT, 'config write blocked'); END`); err != nil {
			t.Fatalf("create trigger: %v", err)
		}
		if _, err := m.PutConfig(ctx, "tmdb", map[string]*string{"token": ptr("new-token")}); err == nil {
			t.Fatal("PutConfig succeeded despite trigger, want error")
		}
		integrationRow, err := m.readQ().ObterIntegrationConfig(ctx, "tmdb")
		if err != nil {
			t.Fatalf("ObterIntegrationConfig after failed write: %v", err)
		}
		var stored map[string]string
		if err := json.Unmarshal([]byte(integrationRow.ValuesJson), &stored); err != nil {
			t.Fatalf("stored values: %v", err)
		}
		if stored["token"] != "old-token" || stored["api_key"] != "old-key" {
			t.Errorf("integration config changed after failed transaction: %+v", stored)
		}
		if _, err := database.Write.ExecContext(ctx, `DROP TRIGGER abort_integration_config_update`); err != nil {
			t.Fatalf("drop trigger: %v", err)
		}
		if _, err := m.PutConfig(ctx, "tmdb", map[string]*string{"token": ptr("new-token")}); err != nil {
			t.Fatalf("PutConfig after dropping trigger: %v", err)
		}
		integrationRow, err = m.readQ().ObterIntegrationConfig(ctx, "tmdb")
		if err != nil {
			t.Fatalf("ObterIntegrationConfig after successful write: %v", err)
		}
		stored = nil
		if err := json.Unmarshal([]byte(integrationRow.ValuesJson), &stored); err != nil {
			t.Fatalf("stored values after success: %v", err)
		}
		if stored["token"] != "new-token" || stored["api_key"] != "old-key" {
			t.Errorf("integration config after successful merge = %+v", stored)
		}
	})
}
