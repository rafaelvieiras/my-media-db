// Package pluginapi defines the data shapes and the management contract shared
// by the plugin manager (internal/pluginmgr) and the HTTP layer
// (internal/server). It has no database, provider or HTTP dependencies: the
// server depends on the Manager interface, the manager implements it, and the
// management API can be tested with a fake.
package pluginapi

import (
	"context"
	"errors"
)

// Sentinel errors map to the HTTP status of the management API:
// ErrNotFound -> 404, ErrInvalid -> 422, ErrConflict -> 409.
var (
	ErrNotFound = errors.New("plugin: not found")
	ErrInvalid  = errors.New("plugin: invalid")
	ErrConflict = errors.New("plugin: conflict")
)

// Permission is one permission declared by a plugin manifest. Granted tells
// whether the admin approved it at install time. The host enforces what it can
// (capabilities and secret delivery); `network` is a consent declaration.
type Permission struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Granted     bool   `json:"granted"`
}

// Option is one alternative of a select/multi config field.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ConfigField is one configurable field of a plugin. Secret fields never carry
// Value in the response, only Defined/Source. Source is "env" or "database"
// when a value exists; empty otherwise. OverriddenByEnv is true when the
// environment defines the field and the database value is ignored (ADR-0056).
type ConfigField struct {
	Name            string   `json:"name"`
	Label           string   `json:"label"`
	Type            string   `json:"type"` // text|secret|select|bool|number|multi
	Required        bool     `json:"required"`
	Help            string   `json:"help,omitempty"`
	Placeholder     string   `json:"placeholder,omitempty"`
	Options         []Option `json:"options,omitempty"`
	Defined         bool     `json:"defined"`
	Source          string   `json:"source,omitempty"`
	Value           *string  `json:"value,omitempty"`
	OverriddenByEnv bool     `json:"overridden_by_env,omitempty"`
}

// Summary is one plugin item of GET /api/v1/plugins. Status is one of:
// discovered, invalid, disabled, running, stopped, error, integrity_failed,
// missing.
type Summary struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	Version      string       `json:"version"`
	Protocol     int          `json:"protocol"`
	Builtin      bool         `json:"builtin"`
	Installed    bool         `json:"installed"`
	Enabled      bool         `json:"enabled"`
	Status       string       `json:"status"`
	Configured   bool         `json:"configured"`
	Error        string       `json:"error,omitempty"`
	Restarts     int          `json:"restarts"`
	LastError    string       `json:"last_error,omitempty"`
	StartedAt    string       `json:"started_at,omitempty"`
	Capabilities []string     `json:"capabilities"`
	Permissions  []Permission `json:"permissions"`
	Checksum     string       `json:"checksum,omitempty"`
	InstalledAt  string       `json:"installed_at,omitempty"`
	UpdatedAt    string       `json:"updated_at,omitempty"`
}

// Detail is GET /api/v1/plugins/{id}: the summary plus the config schema and
// the current effective values of its fields. RestartRequired is the global
// pending-restart flag (any install/uninstall/enable/disable changed since
// boot).
type Detail struct {
	Summary
	ConfigFields    []ConfigField `json:"config_fields"`
	RestartRequired bool          `json:"restart_required"`
}

// ListResult is GET /api/v1/plugins.
type ListResult struct {
	Plugins         []Summary `json:"plugins"`
	RestartRequired bool      `json:"restart_required"`
	PluginsDir      string    `json:"plugins_dir"`
}

// Manager is the management contract consumed by the HTTP layer.
// Implementations return the sentinel errors above for the HTTP mapping.
type Manager interface {
	// List returns installed plugins plus discovered/invalid directories.
	List(ctx context.Context) (ListResult, error)
	// Get returns one plugin (installed or discovered). ErrNotFound when no
	// installed row and no discovered directory with that id exist.
	Get(ctx context.Context, id string) (Detail, error)
	// Install registers a discovered plugin, or re-pins an installed plugin
	// whose files changed (version, checksum, permissions, manifest). It
	// preserves the enabled flag and config. ErrNotFound when not discovered;
	// ErrInvalid when the manifest or binary is invalid.
	Install(ctx context.Context, id string) (Detail, error)
	// Uninstall removes an installed external plugin registration and its
	// config, leaving files on disk. ErrConflict for a built-in plugin;
	// ErrNotFound when not installed.
	Uninstall(ctx context.Context, id string) error
	// SetEnabled persists the enabled flag. ErrNotFound when not installed.
	SetEnabled(ctx context.Context, id string, enabled bool) (Detail, error)
	// PutConfig applies a partial update to the config of an installed plugin
	// (nil removes a key; absent keys are untouched). ErrNotFound when not
	// installed; ErrInvalid for an unknown field or malformed value. It returns
	// the fresh Detail with secrets redacted.
	PutConfig(ctx context.Context, id string, values map[string]*string) (Detail, error)
}

// RestartTrigger is installed on the server so the admin endpoint can ask the
// main loop to restart the application.
type RestartTrigger func()
