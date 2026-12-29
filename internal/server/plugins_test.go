package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
)

// fakePluginManager implements pluginapi.Manager, recording calls and returning
// configurable fixtures/errors so the HTTP layer can be tested in isolation.
type fakePluginManager struct {
	listResult pluginapi.ListResult
	listErr    error

	detail pluginapi.Detail
	getErr error

	installDetail pluginapi.Detail
	installErr    error

	uninstallErr error

	enabledDetail pluginapi.Detail
	setEnabledErr error

	configDetail pluginapi.Detail
	putConfigErr error

	calls       []string
	lastID      string
	lastEnabled *bool
	lastValues  map[string]*string
}

func (f *fakePluginManager) List(context.Context) (pluginapi.ListResult, error) {
	f.calls = append(f.calls, "List")
	return f.listResult, f.listErr
}

func (f *fakePluginManager) Get(_ context.Context, id string) (pluginapi.Detail, error) {
	f.calls = append(f.calls, "Get")
	f.lastID = id
	return f.detail, f.getErr
}

func (f *fakePluginManager) Install(_ context.Context, id string) (pluginapi.Detail, error) {
	f.calls = append(f.calls, "Install")
	f.lastID = id
	return f.installDetail, f.installErr
}

func (f *fakePluginManager) Uninstall(_ context.Context, id string) error {
	f.calls = append(f.calls, "Uninstall")
	f.lastID = id
	return f.uninstallErr
}

func (f *fakePluginManager) SetEnabled(_ context.Context, id string, enabled bool) (pluginapi.Detail, error) {
	f.calls = append(f.calls, "SetEnabled")
	f.lastID = id
	v := enabled
	f.lastEnabled = &v
	return f.enabledDetail, f.setEnabledErr
}

func (f *fakePluginManager) PutConfig(_ context.Context, id string, values map[string]*string) (pluginapi.Detail, error) {
	f.calls = append(f.calls, "PutConfig")
	f.lastID = id
	f.lastValues = values
	return f.configDetail, f.putConfigErr
}

func pluginStrPtr(s string) *string { return &s }

func samplePluginDetail() pluginapi.Detail {
	return pluginapi.Detail{
		Summary: pluginapi.Summary{
			ID:          "tmdb",
			Name:        "TMDB",
			Description: "The Movie Database",
			Version:     "1.2.3",
			Protocol:    1,
			Builtin:     true,
			Installed:   true,
			Enabled:     true,
			Status:      "running",
			Configured:  true,
			Restarts:    2,
			StartedAt:   "2026-12-29T10:01:00Z",
			Capabilities: []string{
				"search",
				"detail",
			},
			Permissions: []pluginapi.Permission{
				{Name: "secrets", Description: "Read secret config fields", Granted: true},
				{Name: "network", Description: "Make outbound network requests", Granted: false},
			},
			Checksum:    "sha256:abc",
			InstalledAt: "2026-12-29T10:00:00Z",
			UpdatedAt:   "2026-12-29T10:05:00Z",
		},
		ConfigFields: []pluginapi.ConfigField{
			{
				Name:     "api_key",
				Label:    "API Key",
				Type:     "secret",
				Required: true,
				Defined:  true,
				Source:   "database",
			},
			{
				Name:            "language",
				Label:           "Language",
				Type:            "text",
				Defined:         true,
				Source:          "env",
				Value:           pluginStrPtr("en-US"),
				OverriddenByEnv: true,
			},
		},
		RestartRequired: false,
	}
}

func newFakePluginManager() *fakePluginManager {
	detail := samplePluginDetail()
	return &fakePluginManager{
		listResult: pluginapi.ListResult{
			Plugins:         []pluginapi.Summary{detail.Summary},
			RestartRequired: true,
			PluginsDir:      "/data/plugins",
		},
		detail:        detail,
		installDetail: detail,
		enabledDetail: detail,
		configDetail:  detail,
	}
}

// setupPluginsServer starts a Server with a temporary migrated database and
// the given plugin manager / options. A nil manager leaves s.plugins nil, the
// same state as a server built without WithPluginManager.
func setupPluginsServer(t *testing.T, m pluginapi.Manager, opts ...Option) http.Handler {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "plugins.sqlite")
	database, err := db.Open(db.Config{Path: dbPath})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	allOpts := make([]Option, 0, len(opts)+1)
	if m != nil {
		allOpts = append(allOpts, WithPluginManager(m))
	}
	allOpts = append(allOpts, opts...)
	h, err := New("v-test", database, allOpts...).Handler()
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}
	return h
}

func TestListPluginsJSONShape(t *testing.T) {
	m := newFakePluginManager()
	h := setupPluginsServer(t, m)

	rec := do(t, h, http.MethodGet, "/api/v1/plugins", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if len(m.calls) != 1 || m.calls[0] != "List" {
		t.Fatalf("calls = %v, want [List]", m.calls)
	}

	raw := decodeMap(t, rec.Body)
	if raw["plugins_dir"] != "/data/plugins" {
		t.Errorf("plugins_dir = %v, want /data/plugins", raw["plugins_dir"])
	}
	if raw["restart_required"] != true {
		t.Errorf("restart_required = %v, want true", raw["restart_required"])
	}
	pluginsRaw, ok := raw["plugins"].([]any)
	if !ok || len(pluginsRaw) != 1 {
		t.Fatalf("plugins = %v, want one item", raw["plugins"])
	}
	item, ok := pluginsRaw[0].(map[string]any)
	if !ok {
		t.Fatalf("plugins[0] = %v, want object", pluginsRaw[0])
	}
	checks := map[string]any{
		"id":           "tmdb",
		"name":         "TMDB",
		"description":  "The Movie Database",
		"version":      "1.2.3",
		"protocol":     float64(1),
		"builtin":      true,
		"installed":    true,
		"enabled":      true,
		"status":       "running",
		"configured":   true,
		"restarts":     float64(2),
		"checksum":     "sha256:abc",
		"installed_at": "2026-12-29T10:00:00Z",
		"updated_at":   "2026-12-29T10:05:00Z",
		"started_at":   "2026-12-29T10:01:00Z",
	}
	for key, want := range checks {
		if got := item[key]; got != want {
			t.Errorf("plugins[0].%s = %v, want %v", key, got, want)
		}
	}
	caps, ok := item["capabilities"].([]any)
	if !ok || len(caps) != 2 {
		t.Errorf("capabilities = %v, want 2 items", item["capabilities"])
	}
	perms, ok := item["permissions"].([]any)
	if !ok || len(perms) != 2 {
		t.Fatalf("permissions = %v, want 2 items", item["permissions"])
	}
	firstPerm, ok := perms[0].(map[string]any)
	if !ok || firstPerm["name"] != "secrets" || firstPerm["granted"] != true {
		t.Errorf("permissions[0] = %v, want secrets granted", perms[0])
	}
	if _, has := item["config_fields"]; has {
		t.Errorf("list item should not carry config_fields: %v", item)
	}
}

func TestGetPlugin(t *testing.T) {
	m := newFakePluginManager()
	h := setupPluginsServer(t, m)

	rec := do(t, h, http.MethodGet, "/api/v1/plugins/tmdb", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if len(m.calls) != 1 || m.calls[0] != "Get" || m.lastID != "tmdb" {
		t.Fatalf("calls = %v, lastID = %q, want Get(tmdb)", m.calls, m.lastID)
	}

	raw := decodeMap(t, rec.Body)
	if raw["id"] != "tmdb" {
		t.Errorf("id = %v, want tmdb", raw["id"])
	}
	if raw["restart_required"] != false {
		t.Errorf("restart_required = %v, want false", raw["restart_required"])
	}
	fields, ok := raw["config_fields"].([]any)
	if !ok || len(fields) != 2 {
		t.Fatalf("config_fields = %v, want 2 items", raw["config_fields"])
	}
	secret, ok := fields[0].(map[string]any)
	if !ok {
		t.Fatalf("config_fields[0] = %v, want object", fields[0])
	}
	if secret["name"] != "api_key" || secret["type"] != "secret" || secret["source"] != "database" {
		t.Errorf("secret field = %v, want api_key secret from database", secret)
	}
	if _, has := secret["value"]; has {
		t.Errorf("secret field must not expose value: %v", secret)
	}
	plain, ok := fields[1].(map[string]any)
	if !ok || plain["name"] != "language" || plain["value"] != "en-US" {
		t.Errorf("plain field = %v, want language=en-US", fields[1])
	}
}

func TestInstallPlugin(t *testing.T) {
	m := newFakePluginManager()
	installed := samplePluginDetail()
	installed.ID = "ext"
	installed.Builtin = false
	installed.Name = "External"
	m.installDetail = installed
	h := setupPluginsServer(t, m)

	rec := do(t, h, http.MethodPost, "/api/v1/plugins/ext/install", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if len(m.calls) != 1 || m.calls[0] != "Install" || m.lastID != "ext" {
		t.Fatalf("calls = %v, lastID = %q, want Install(ext)", m.calls, m.lastID)
	}
	var got pluginapi.Detail
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode detail: %v (body=%s)", err, rec.Body.String())
	}
	if got.ID != "ext" || got.Builtin {
		t.Errorf("detail = %+v, want ext non-builtin", got)
	}
}

func TestUninstallPlugin204(t *testing.T) {
	m := newFakePluginManager()
	h := setupPluginsServer(t, m)

	rec := do(t, h, http.MethodDelete, "/api/v1/plugins/ext", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body=%s)", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Errorf("body = %q, want empty 204 body", rec.Body.String())
	}
	if len(m.calls) != 1 || m.calls[0] != "Uninstall" || m.lastID != "ext" {
		t.Fatalf("calls = %v, lastID = %q, want Uninstall(ext)", m.calls, m.lastID)
	}
}

func TestSetPluginEnabledSuccess(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			m := newFakePluginManager()
			h := setupPluginsServer(t, m)

			rec := do(t, h, http.MethodPut, "/api/v1/plugins/ext/enabled",
				map[string]any{"enabled": enabled})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
			}
			if len(m.calls) != 1 || m.calls[0] != "SetEnabled" || m.lastID != "ext" {
				t.Fatalf("calls = %v, lastID = %q, want SetEnabled(ext)", m.calls, m.lastID)
			}
			if m.lastEnabled == nil || *m.lastEnabled != enabled {
				t.Fatalf("lastEnabled = %v, want %t", m.lastEnabled, enabled)
			}
			var got pluginapi.Detail
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode detail: %v (body=%s)", err, rec.Body.String())
			}
			if got.ID != "tmdb" {
				t.Errorf("detail id = %q, want tmdb fixture", got.ID)
			}
		})
	}
}

func TestSetPluginEnabledInvalidBody(t *testing.T) {
	m := newFakePluginManager()
	h := setupPluginsServer(t, m)
	cases := []struct {
		name string
		body any
	}{
		{name: "malformed JSON", body: []byte("{invalid")},
		{name: "missing enabled field", body: map[string]any{"other": true}},
		{name: "empty object", body: []byte("{}")},
		{name: "null body", body: []byte("null")},
		{name: "wrong type", body: map[string]any{"enabled": "yes"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, h, http.MethodPut, "/api/v1/plugins/ext/enabled", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
			}
			checkErrorShape(t, rec, "invalid_body")
		})
	}
	if len(m.calls) != 0 {
		t.Fatalf("manager calls = %v, want none for invalid bodies", m.calls)
	}
}

func TestPutPluginConfigSuccess(t *testing.T) {
	m := newFakePluginManager()
	h := setupPluginsServer(t, m)

	body := map[string]*string{
		"api_key":  pluginStrPtr("secret-value"),
		"language": nil,
	}
	rec := do(t, h, http.MethodPut, "/api/v1/plugins/tmdb/config",
		map[string]any{"values": body})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if len(m.calls) != 1 || m.calls[0] != "PutConfig" || m.lastID != "tmdb" {
		t.Fatalf("calls = %v, lastID = %q, want PutConfig(tmdb)", m.calls, m.lastID)
	}
	if len(m.lastValues) != 2 {
		t.Fatalf("values = %v, want 2 keys", m.lastValues)
	}
	apiKey, ok := m.lastValues["api_key"]
	if !ok || apiKey == nil || *apiKey != "secret-value" {
		t.Errorf("values[api_key] = %v, want secret-value", m.lastValues["api_key"])
	}
	language, ok := m.lastValues["language"]
	if !ok || language != nil {
		t.Errorf("values[language] = (present=%t, %v), want present nil", ok, language)
	}
	var got pluginapi.Detail
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode detail: %v (body=%s)", err, rec.Body.String())
	}
	if got.ID != "tmdb" {
		t.Errorf("detail id = %q, want tmdb fixture", got.ID)
	}
}

func TestPutPluginConfigInvalidBody(t *testing.T) {
	m := newFakePluginManager()
	h := setupPluginsServer(t, m)
	cases := []struct {
		name       string
		body       any
		wantStatus int
	}{
		{name: "empty values", body: map[string]any{"values": map[string]any{}}, wantStatus: http.StatusUnprocessableEntity},
		{name: "missing values", body: map[string]any{}, wantStatus: http.StatusUnprocessableEntity},
		{name: "null values", body: map[string]any{"values": nil}, wantStatus: http.StatusUnprocessableEntity},
		{name: "malformed JSON", body: []byte("{invalid"), wantStatus: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, h, http.MethodPut, "/api/v1/plugins/tmdb/config", tc.body)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			checkErrorShape(t, rec, "invalid_body")
		})
	}
	if len(m.calls) != 0 {
		t.Fatalf("manager calls = %v, want none for invalid bodies", m.calls)
	}
}

func TestPluginManagerErrorMapping(t *testing.T) {
	configBody := map[string]any{"values": map[string]string{"language": "en-US"}}
	cases := []struct {
		name       string
		configure  func(*fakePluginManager)
		method     string
		path       string
		body       any
		wantStatus int
		wantCode   string
	}{
		{
			name:       "not found maps to 404",
			configure:  func(m *fakePluginManager) { m.getErr = fmt.Errorf("lookup: %w", pluginapi.ErrNotFound) },
			method:     http.MethodGet,
			path:       "/api/v1/plugins/missing",
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "invalid maps to 422 on install",
			configure:  func(m *fakePluginManager) { m.installErr = fmt.Errorf("manifest: %w", pluginapi.ErrInvalid) },
			method:     http.MethodPost,
			path:       "/api/v1/plugins/ext/install",
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "invalid_request",
		},
		{
			name:       "invalid maps to 422 on config",
			configure:  func(m *fakePluginManager) { m.putConfigErr = fmt.Errorf("config: %w", pluginapi.ErrInvalid) },
			method:     http.MethodPut,
			path:       "/api/v1/plugins/tmdb/config",
			body:       configBody,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "invalid_request",
		},
		{
			name:       "conflict maps to 409 on uninstall",
			configure:  func(m *fakePluginManager) { m.uninstallErr = fmt.Errorf("builtin: %w", pluginapi.ErrConflict) },
			method:     http.MethodDelete,
			path:       "/api/v1/plugins/tmdb",
			wantStatus: http.StatusConflict,
			wantCode:   "conflict",
		},
		{
			name:       "not found maps to 404 on enabled",
			configure:  func(m *fakePluginManager) { m.setEnabledErr = pluginapi.ErrNotFound },
			method:     http.MethodPut,
			path:       "/api/v1/plugins/ghost/enabled",
			body:       map[string]any{"enabled": true},
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "not found maps to 404 on config",
			configure:  func(m *fakePluginManager) { m.putConfigErr = pluginapi.ErrNotFound },
			method:     http.MethodPut,
			path:       "/api/v1/plugins/ghost/config",
			body:       configBody,
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "unknown maps to 500",
			configure:  func(m *fakePluginManager) { m.listErr = fmt.Errorf("boom") },
			method:     http.MethodGet,
			path:       "/api/v1/plugins",
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newFakePluginManager()
			tc.configure(m)
			h := setupPluginsServer(t, m)
			rec := do(t, h, tc.method, tc.path, tc.body)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			checkErrorShape(t, rec, tc.wantCode)
			if tc.wantStatus == http.StatusInternalServerError && strings.Contains(rec.Body.String(), "boom") {
				t.Errorf("internal error leaked detail: %s", rec.Body.String())
			}
		})
	}
}

func TestPluginRoutesUnavailableWithoutManager(t *testing.T) {
	h := setupPluginsServer(t, nil)
	cases := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{name: "list", method: http.MethodGet, path: "/api/v1/plugins"},
		{name: "get", method: http.MethodGet, path: "/api/v1/plugins/tmdb"},
		{name: "install", method: http.MethodPost, path: "/api/v1/plugins/ext/install"},
		{name: "uninstall", method: http.MethodDelete, path: "/api/v1/plugins/ext"},
		{name: "enabled", method: http.MethodPut, path: "/api/v1/plugins/ext/enabled",
			body: map[string]any{"enabled": true}},
		{name: "config", method: http.MethodPut, path: "/api/v1/plugins/ext/config",
			body: map[string]any{"values": map[string]string{"token": "x"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, h, tc.method, tc.path, tc.body)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503 (body=%s)", rec.Code, rec.Body.String())
			}
			checkErrorShape(t, rec, "unavailable")
			var env errorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode error envelope: %v", err)
			}
			if env.Error.Message != "plugin manager unavailable" {
				t.Errorf("message = %q, want %q", env.Error.Message, "plugin manager unavailable")
			}
		})
	}
}

func TestSystemRestartResponds202ThenTriggersOnce(t *testing.T) {
	m := newFakePluginManager()
	var rec *httptest.ResponseRecorder
	triggers := 0
	statusAtTrigger := -1
	bodyAtTrigger := ""
	trigger := func() {
		triggers++
		if rec != nil {
			statusAtTrigger = rec.Code
			bodyAtTrigger = rec.Body.String()
		}
	}
	h := setupPluginsServer(t, m, WithRestartRequest(trigger))

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/restart", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (body=%s)", rec.Code, rec.Body.String())
	}
	if triggers != 1 {
		t.Fatalf("triggers = %d, want 1", triggers)
	}
	if statusAtTrigger != http.StatusAccepted {
		t.Errorf("status at trigger = %d, want 202 (response must be written first)", statusAtTrigger)
	}
	if !strings.Contains(bodyAtTrigger, `"status":"restarting"`) {
		t.Errorf("body at trigger = %q, want restarting JSON already written", bodyAtTrigger)
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v (body=%s)", err, rec.Body.String())
	}
	if got["status"] != "restarting" {
		t.Errorf("status = %q, want restarting", got["status"])
	}
	if len(m.calls) != 0 {
		t.Errorf("plugin manager calls = %v, want none", m.calls)
	}
}

func TestSystemRestartUnavailableWithoutTrigger(t *testing.T) {
	h := setupPluginsServer(t, newFakePluginManager())
	rec := do(t, h, http.MethodPost, "/api/v1/system/restart", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body=%s)", rec.Code, rec.Body.String())
	}
	checkErrorShape(t, rec, "unavailable")
}

func TestPluginRoutingKeepsAPIContract(t *testing.T) {
	m := newFakePluginManager()
	h := setupPluginsServer(t, m)

	recHealth := do(t, h, http.MethodGet, "/api/v1/health", nil)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/health status = %d, want 200 (body=%s)", recHealth.Code, recHealth.Body.String())
	}

	cases := []struct {
		name   string
		method string
		path   string
	}{
		{name: "unknown plugin subpath", method: http.MethodGet, path: "/api/v1/plugins/tmdb/nope"},
		{name: "wrong method on plugins", method: http.MethodPost, path: "/api/v1/plugins"},
		{name: "wrong method on restart", method: http.MethodGet, path: "/api/v1/system/restart"},
		{name: "unknown API route", method: http.MethodGet, path: "/api/v1/rota-inexistente"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, h, tc.method, tc.path, nil)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404 JSON (body=%s)", rec.Code, rec.Body.String())
			}
			checkErrorShape(t, rec, "not_found")
		})
	}
	if len(m.calls) != 0 {
		t.Errorf("manager calls = %v, want none for unmatched routes", m.calls)
	}
}
