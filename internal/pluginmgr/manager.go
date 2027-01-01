package pluginmgr

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/integration"
	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
)

// Config configures the plugin manager. DB is required (plugin and
// plugin_config tables, migration 0034). Dir is the plugins directory scanned
// for external plugins. Version is the application version recorded in the
// built-in rows when they are first seeded. Resolver resolves the built-in
// credentials (environment over integration_config); nil falls back to a
// resolver over DB.
type Config struct {
	DB       *db.DB
	Dir      string
	Version  string
	Resolver *integration.Resolver
}

// bootState is the fingerprint of an installed row at boot. Restart-required
// compares current rows against these snapshots.
type bootState struct {
	fingerprint string
	enabled     bool
}

// Manager implements pluginapi.Manager.
type Manager struct {
	cfg      Config
	dir      string
	db       *db.DB
	resolver *integration.Resolver
	hooks    managerHooks

	mu       sync.Mutex
	runtimes map[string]*runtimeState
	closed   bool

	boot map[string]bootState

	libraryTypeMu    sync.Mutex
	libraryTypeCache map[string]librarytype.Binding
}

var _ pluginapi.Manager = (*Manager)(nil)

// New seeds the built-in TMDB and fanart.tv plugin rows (when absent),
// snapshots boot fingerprints and opens the enabled plugins. Plugin failures
// are recorded as runtime errors and never abort New (ADR-0062, ADR-0063).
func New(ctx context.Context, cfg Config) (*Manager, error) {
	return newManager(ctx, cfg, defaultHooks())
}

func newManager(ctx context.Context, cfg Config, hooks managerHooks) (*Manager, error) {
	if cfg.DB == nil {
		return nil, errors.New("pluginmgr: Config.DB is required")
	}
	if cfg.Dir == "" {
		return nil, errors.New("pluginmgr: Config.Dir is required")
	}
	resolver := cfg.Resolver
	if resolver == nil {
		resolver = integration.NovoResolver(cfg.DB)
	}
	m := &Manager{
		cfg:              cfg,
		dir:              cfg.Dir,
		db:               cfg.DB,
		resolver:         resolver,
		hooks:            hooks.withDefaults(),
		runtimes:         make(map[string]*runtimeState),
		boot:             make(map[string]bootState),
		libraryTypeCache: make(map[string]librarytype.Binding),
	}
	if err := m.seedBuiltin(ctx); err != nil {
		return nil, err
	}
	rows, err := m.listRows(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		m.boot[row.ID] = bootState{
			fingerprint: rowFingerprint(row),
			enabled:     row.Enabled != 0,
		}
	}
	var builtinRows, externalRows []sqlcgen.Plugin
	for _, row := range rows {
		if isBuiltinRow(row) {
			builtinRows = append(builtinRows, row)
		} else {
			externalRows = append(externalRows, row)
		}
	}
	sort.Slice(builtinRows, func(i, j int) bool { return builtinRank(builtinRows[i].ID) < builtinRank(builtinRows[j].ID) })
	sort.Slice(externalRows, func(i, j int) bool { return externalRows[i].ID < externalRows[j].ID })
	for _, row := range builtinRows {
		m.bootRow(ctx, row)
	}
	for _, row := range externalRows {
		m.bootRow(ctx, row)
	}
	return m, nil
}

func (m *Manager) readQ() *sqlcgen.Queries  { return sqlcgen.New(m.db.Read) }
func (m *Manager) writeQ() *sqlcgen.Queries { return sqlcgen.New(m.db.Write) }

// withWriteTx runs fn inside one transaction on the single writer pool. Any
// error rolls the transaction back; only a nil error commits. Callers must not
// use m.readQ inside fn: reads there hit the separate read pool and could miss
// writes already made in the transaction.
func (m *Manager) withWriteTx(ctx context.Context, fn func(q *sqlcgen.Queries) error) error {
	tx, err := m.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(sqlcgen.New(tx)); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Manager) listRows(ctx context.Context) ([]sqlcgen.Plugin, error) {
	rows, err := m.readQ().ListPlugins(ctx)
	if err != nil {
		return nil, fmt.Errorf("pluginmgr: listing installed plugins: %w", err)
	}
	return rows, nil
}

// seedBuiltin inserts each built-in plugin row when absent (enabled by
// default) and refreshes its stored metadata to the current built-in manifest
// when it already exists. The refresh preserves the persisted enabled flag,
// installed_at (the upsert conflict path never touches it) and the
// integration config. One-time upgrade rule (ADR-0063): when the fanart.tv row
// does not exist yet, the database predates the two-builtin layout, so a
// pre-existing tmdb row left disabled by the v0.36 default seed is enabled
// once instead of silently losing TMDB after the in-process fallback is gone.
func (m *Manager) seedBuiltin(ctx context.Context) error {
	return m.withWriteTx(ctx, func(q *sqlcgen.Queries) error {
		_, err := q.GetPlugin(ctx, builtinFanartID)
		upgrading := errors.Is(err, sql.ErrNoRows)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("pluginmgr: reading built-in %s plugin: %w", builtinFanartID, err)
		}
		for _, spec := range builtinPluginSpecs() {
			if err := m.seedOneBuiltin(ctx, q, spec, upgrading); err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *Manager) seedOneBuiltin(ctx context.Context, q *sqlcgen.Queries, spec builtinPluginSpec, upgrading bool) error {
	manifest, err := builtinManifest(spec.id, m.cfg.Version)
	if err != nil {
		return err
	}
	manifestJSON, err := manifest.canonicalJSON()
	if err != nil {
		return fmt.Errorf("pluginmgr: encoding built-in %s manifest: %w", spec.id, err)
	}
	capabilitiesJSON, err := json.Marshal(spec.capabilities)
	if err != nil {
		return fmt.Errorf("pluginmgr: encoding built-in %s capabilities: %w", spec.id, err)
	}
	permissionsJSON, err := json.Marshal(permissionsFromManifest(manifest.Permissions, true))
	if err != nil {
		return fmt.Errorf("pluginmgr: encoding built-in %s permissions: %w", spec.id, err)
	}
	desired := sqlcgen.UpsertPluginParams{
		ID:               spec.id,
		Name:             manifest.Name,
		Description:      manifest.Description,
		Version:          manifest.Version,
		Protocol:         int64(manifest.Protocol),
		ManifestJson:     manifestJSON,
		BinaryPath:       "",
		BinarySha256:     "",
		CapabilitiesJson: string(capabilitiesJSON),
		PermissionsJson:  string(permissionsJSON),
		Builtin:          1,
	}
	existing, err := q.GetPlugin(ctx, spec.id)
	switch {
	case err == nil:
		desired.Enabled = existing.Enabled
		if upgrading && spec.id == builtinTMDBID && existing.Enabled == 0 {
			desired.Enabled = 1
		}
		if existing.Name == desired.Name &&
			existing.Description == desired.Description &&
			existing.Version == desired.Version &&
			existing.Protocol == desired.Protocol &&
			existing.ManifestJson == desired.ManifestJson &&
			existing.BinaryPath == desired.BinaryPath &&
			existing.BinarySha256 == desired.BinarySha256 &&
			existing.CapabilitiesJson == desired.CapabilitiesJson &&
			existing.PermissionsJson == desired.PermissionsJson &&
			existing.Enabled == desired.Enabled &&
			existing.Builtin == desired.Builtin {
			return nil
		}
		if _, err := q.UpsertPlugin(ctx, desired); err != nil {
			return fmt.Errorf("pluginmgr: refreshing built-in %s plugin: %w", spec.id, err)
		}
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("pluginmgr: reading built-in %s plugin: %w", spec.id, err)
	}
	// Built-in providers are enabled by default on a fresh database; after
	// the rows exist the database is the only lifecycle authority.
	desired.Enabled = 1
	if _, err := q.UpsertPlugin(ctx, desired); err != nil {
		return fmt.Errorf("pluginmgr: seeding built-in %s plugin: %w", spec.id, err)
	}
	return nil
}

// rowFingerprint captures the fields whose change requires a restart: enabled
// state, pinned binary checksum, manifest snapshot, binary path and builtin
// marker. Config is intentionally absent (config is live).
type fingerprint struct {
	ID           string `json:"id"`
	Enabled      bool   `json:"enabled"`
	BinarySHA256 string `json:"binary_sha256"`
	ManifestJSON string `json:"manifest_json"`
	BinaryPath   string `json:"binary_path"`
	Builtin      bool   `json:"builtin"`
}

// isBuiltinRow reports whether row describes a bundled plugin. The reserved ids
// are also treated as built-in so a manually altered row cannot shadow a
// built-in with an external manifest.
func isBuiltinRow(row sqlcgen.Plugin) bool {
	return row.Builtin != 0 || isBuiltinPluginID(row.ID)
}

func rowFingerprint(row sqlcgen.Plugin) string {
	raw, err := json.Marshal(fingerprint{
		ID:           row.ID,
		Enabled:      row.Enabled != 0,
		BinarySHA256: row.BinarySha256,
		ManifestJSON: row.ManifestJson,
		BinaryPath:   row.BinaryPath,
		Builtin:      row.Builtin != 0,
	})
	if err != nil {
		return fmt.Sprintf("%s|%t|%s|%s|%s|%t",
			row.ID, row.Enabled != 0, row.BinarySha256, row.ManifestJson, row.BinaryPath, row.Builtin != 0)
	}
	return string(raw)
}

// restartRequired compares current installed rows against the boot
// fingerprints. Changing config only does not require restart; adding or
// changing an installed row or removing a row that was enabled at boot does.
func (m *Manager) restartRequired(ctx context.Context) (bool, error) {
	rows, err := m.listRows(ctx)
	if err != nil {
		return false, err
	}
	current := make(map[string]bool, len(rows))
	for _, row := range rows {
		current[row.ID] = true
		state, existed := m.boot[row.ID]
		if !existed {
			return true, nil
		}
		if rowFingerprint(row) != state.fingerprint {
			return true, nil
		}
	}
	for id, state := range m.boot {
		if current[id] {
			continue
		}
		if state.enabled {
			return true, nil
		}
	}
	return false, nil
}

func (m *Manager) storedManifest(row sqlcgen.Plugin) (manifest, bool) {
	parsed, err := parseManifest([]byte(row.ManifestJson), row.ID)
	if err != nil {
		return manifest{}, false
	}
	return parsed, true
}

func (m *Manager) readPluginConfigValues(ctx context.Context, id string) (map[string]string, error) {
	values := map[string]string{}
	row, err := m.readQ().GetPluginConfig(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return values, nil
		}
		return nil, fmt.Errorf("pluginmgr: reading config for plugin %q: %w", id, err)
	}
	if row.ValuesJson == "" {
		return values, nil
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(row.ValuesJson), &parsed); err != nil || parsed == nil {
		return map[string]string{}, nil
	}
	return parsed, nil
}

func (m *Manager) summaryForRow(ctx context.Context, row sqlcgen.Plugin, rt runtimeState) (pluginapi.Summary, error) {
	summary := pluginapi.Summary{
		ID:           row.ID,
		Name:         row.Name,
		Description:  row.Description,
		Version:      row.Version,
		Protocol:     int(row.Protocol),
		Builtin:      isBuiltinRow(row),
		Installed:    true,
		Enabled:      row.Enabled != 0,
		Capabilities: decodeCapabilities(row.CapabilitiesJson),
		Permissions:  decodePermissions(row.PermissionsJson),
		Checksum:     row.BinarySha256,
		InstalledAt:  row.InstalledAt,
		UpdatedAt:    row.UpdatedAt,
	}
	if isBuiltinRow(row) {
		spec, ok := builtinSpecFor(row.ID)
		if !ok {
			return pluginapi.Summary{}, fmt.Errorf("pluginmgr: unknown built-in plugin %q", row.ID)
		}
		effective := m.resolver.Valores(ctx, spec.descriptor.Slug(), spec.descriptor.Campos())
		summary.Configured = spec.descriptor.Configurada(effective)
	} else if manifest, ok := m.storedManifest(row); ok {
		values, err := m.readPluginConfigValues(ctx, row.ID)
		if err != nil {
			return pluginapi.Summary{}, err
		}
		summary.Configured = externalConfigured(manifest, values)
	}
	applyRuntimeStatus(&summary, row, rt)
	return summary, nil
}

func (m *Manager) detailForRow(ctx context.Context, row sqlcgen.Plugin, restartRequired bool) (pluginapi.Detail, error) {
	summary, err := m.summaryForRow(ctx, row, m.runtimeFor(row.ID))
	if err != nil {
		return pluginapi.Detail{}, err
	}
	detail := pluginapi.Detail{
		Summary:         summary,
		ConfigFields:    make([]pluginapi.ConfigField, 0),
		RestartRequired: restartRequired,
	}
	if isBuiltinRow(row) {
		fields, err := m.builtinConfigFields(ctx, row.ID)
		if err != nil {
			return pluginapi.Detail{}, err
		}
		detail.ConfigFields = fields
		return detail, nil
	}
	if manifest, ok := m.storedManifest(row); ok {
		values, err := m.readPluginConfigValues(ctx, row.ID)
		if err != nil {
			return pluginapi.Detail{}, err
		}
		detail.ConfigFields = externalConfigFields(manifest, values)
	}
	return detail, nil
}

// List returns installed plugins, discovered directories and invalid
// directories, sorted by id, plus the global restart-required flag.
func (m *Manager) List(ctx context.Context) (pluginapi.ListResult, error) {
	rows, err := m.listRows(ctx)
	if err != nil {
		return pluginapi.ListResult{}, err
	}
	entries, err := m.scanPlugins()
	if err != nil {
		return pluginapi.ListResult{}, err
	}
	restartRequired, err := m.restartRequired(ctx)
	if err != nil {
		return pluginapi.ListResult{}, err
	}
	result := pluginapi.ListResult{
		Plugins:         make([]pluginapi.Summary, 0, len(rows)+len(entries)),
		RestartRequired: restartRequired,
		PluginsDir:      m.cfg.Dir,
	}
	installed := make(map[string]bool, len(rows))
	for _, row := range rows {
		installed[row.ID] = true
		summary, err := m.summaryForRow(ctx, row, m.runtimeFor(row.ID))
		if err != nil {
			return pluginapi.ListResult{}, err
		}
		result.Plugins = append(result.Plugins, summary)
	}
	for _, entry := range entries {
		if installed[entry.ID] {
			continue
		}
		result.Plugins = append(result.Plugins, summaryForDiscovered(entry))
	}
	sort.Slice(result.Plugins, func(i, j int) bool { return result.Plugins[i].ID < result.Plugins[j].ID })
	return result, nil
}

// Get returns one installed plugin or a discovered/invalid directory entry.
func (m *Manager) Get(ctx context.Context, id string) (pluginapi.Detail, error) {
	restartRequired, err := m.restartRequired(ctx)
	if err != nil {
		return pluginapi.Detail{}, err
	}
	row, err := m.readQ().GetPlugin(ctx, id)
	if err == nil {
		return m.detailForRow(ctx, row, restartRequired)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return pluginapi.Detail{}, fmt.Errorf("pluginmgr: reading plugin %q: %w", id, err)
	}
	entries, err := m.scanPlugins()
	if err != nil {
		return pluginapi.Detail{}, err
	}
	for _, entry := range entries {
		if entry.ID != id {
			continue
		}
		detail := pluginapi.Detail{
			Summary:         summaryForDiscovered(entry),
			ConfigFields:    make([]pluginapi.ConfigField, 0),
			RestartRequired: restartRequired,
		}
		if entry.Valid {
			detail.ConfigFields = externalConfigFields(entry.manifest, map[string]string{})
		}
		return detail, nil
	}
	return pluginapi.Detail{}, pluginapi.ErrNotFound
}

// Install registers a discovered plugin or re-pins an installed plugin whose
// files changed, preserving its enabled flag and stored config.
func (m *Manager) Install(ctx context.Context, id string) (pluginapi.Detail, error) {
	if isBuiltinPluginID(id) {
		return m.Get(ctx, id)
	}
	entries, err := m.scanPlugins()
	if err != nil {
		return pluginapi.Detail{}, err
	}
	var entry *discoveredEntry
	for i := range entries {
		if entries[i].ID == id {
			entry = &entries[i]
			break
		}
	}
	if entry == nil {
		return pluginapi.Detail{}, pluginapi.ErrNotFound
	}
	if !entry.Valid {
		if entry.Err != nil {
			return pluginapi.Detail{}, entry.Err
		}
		return pluginapi.Detail{}, fmt.Errorf("%w: %s", pluginapi.ErrInvalid, entry.Error)
	}
	var enabled int64
	existing, err := m.readQ().GetPlugin(ctx, id)
	switch {
	case err == nil:
		if isBuiltinRow(existing) {
			return pluginapi.Detail{}, pluginapi.ErrConflict
		}
		enabled = existing.Enabled
	case !errors.Is(err, sql.ErrNoRows):
		return pluginapi.Detail{}, fmt.Errorf("pluginmgr: reading plugin %q: %w", id, err)
	}
	capabilitiesJSON, err := json.Marshal(entry.manifest.Capabilities)
	if err != nil {
		return pluginapi.Detail{}, fmt.Errorf("pluginmgr: encoding capabilities for plugin %q: %w", id, err)
	}
	permissionsJSON, err := json.Marshal(permissionsFromManifest(entry.manifest.Permissions, true))
	if err != nil {
		return pluginapi.Detail{}, fmt.Errorf("pluginmgr: encoding permissions for plugin %q: %w", id, err)
	}
	if _, err := m.writeQ().UpsertPlugin(ctx, sqlcgen.UpsertPluginParams{
		ID:               id,
		Name:             entry.manifest.Name,
		Description:      entry.manifest.Description,
		Version:          entry.manifest.Version,
		Protocol:         int64(entry.manifest.Protocol),
		ManifestJson:     entry.ManifestJSON,
		BinaryPath:       entry.manifest.Binary,
		BinarySha256:     entry.Checksum,
		CapabilitiesJson: string(capabilitiesJSON),
		PermissionsJson:  string(permissionsJSON),
		Enabled:          enabled,
		Builtin:          0,
	}); err != nil {
		return pluginapi.Detail{}, fmt.Errorf("pluginmgr: installing plugin %q: %w", id, err)
	}
	return m.Get(ctx, id)
}

// Uninstall removes an installed external plugin registration and its stored
// config atomically in one transaction, leaving the files on disk.
func (m *Manager) Uninstall(ctx context.Context, id string) error {
	return m.withWriteTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.GetPlugin(ctx, id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return pluginapi.ErrNotFound
			}
			return fmt.Errorf("pluginmgr: reading plugin %q: %w", id, err)
		}
		if isBuiltinRow(row) {
			return pluginapi.ErrConflict
		}
		if err := q.DeletePluginConfig(ctx, id); err != nil {
			return fmt.Errorf("pluginmgr: deleting config for plugin %q: %w", id, err)
		}
		affected, err := q.DeletePlugin(ctx, id)
		if err != nil {
			return fmt.Errorf("pluginmgr: deleting plugin %q: %w", id, err)
		}
		if affected == 0 {
			return pluginapi.ErrNotFound
		}
		return nil
	})
}

// SetEnabled persists the enabled flag of an installed plugin.
func (m *Manager) SetEnabled(ctx context.Context, id string, enabled bool) (pluginapi.Detail, error) {
	value := int64(0)
	if enabled {
		value = 1
	}
	if _, err := m.writeQ().SetPluginEnabled(ctx, sqlcgen.SetPluginEnabledParams{
		Enabled: value,
		ID:      id,
	}); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return pluginapi.Detail{}, pluginapi.ErrNotFound
		}
		return pluginapi.Detail{}, fmt.Errorf("pluginmgr: updating plugin %q: %w", id, err)
	}
	return m.Get(ctx, id)
}

// PutConfig applies a partial config update to an installed plugin and
// returns the fresh Detail with secrets redacted.
func (m *Manager) PutConfig(ctx context.Context, id string, values map[string]*string) (pluginapi.Detail, error) {
	row, err := m.readQ().GetPlugin(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return pluginapi.Detail{}, pluginapi.ErrNotFound
		}
		return pluginapi.Detail{}, fmt.Errorf("pluginmgr: reading plugin %q: %w", id, err)
	}
	if isBuiltinRow(row) {
		if err := m.putBuiltinConfig(ctx, row, values); err != nil {
			return pluginapi.Detail{}, err
		}
	} else {
		manifest, ok := m.storedManifest(row)
		if !ok {
			return pluginapi.Detail{}, fmt.Errorf("pluginmgr: stored manifest for plugin %q is invalid", id)
		}
		if err := m.putExternalConfig(ctx, row, manifest, values); err != nil {
			return pluginapi.Detail{}, err
		}
	}
	return m.Get(ctx, id)
}
