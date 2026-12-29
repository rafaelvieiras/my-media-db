package pluginmgr

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginhost"
)

// pluginCallTimeout bounds the pure provider methods of plugin hosts, matching
// the 10s used by the bundled plugins in cmd/mymediadb.
const pluginCallTimeout = 10 * time.Second

// Plugin statuses exposed in pluginapi.Summary.Status.
const (
	statusDiscovered      = "discovered"
	statusInvalid         = "invalid"
	statusDisabled        = "disabled"
	statusRunning         = "running"
	statusStopped         = "stopped"
	statusError           = "error"
	statusIntegrityFailed = "integrity_failed"
	statusMissing         = "missing"
)

// managerHooks isolates process-opening seams for tests. Production uses
// pluginhost.Open, os.Executable and log.Printf.
type managerHooks struct {
	open       func(context.Context, pluginhost.Options) (pluginhost.Host, error)
	executable func() (string, error)
	logf       func(string, ...any)
}

func defaultHooks() managerHooks {
	return managerHooks{
		open:       pluginhost.Open,
		executable: os.Executable,
		logf:       log.Printf,
	}
}

func (h managerHooks) withDefaults() managerHooks {
	if h.open == nil {
		h.open = pluginhost.Open
	}
	if h.executable == nil {
		h.executable = os.Executable
	}
	if h.logf == nil {
		h.logf = log.Printf
	}
	return h
}

// runtimeState is the boot-time runtime record of one installed plugin. A
// plugin with a non-nil host is running; otherwise status/errMsg describe why
// no process exists (disabled, boot error, integrity failure or missing files).
type runtimeState struct {
	host   pluginhost.Host
	status string
	errMsg string
}

func builtinRank(id string) int {
	for i, builtin := range builtinPluginIDs {
		if builtin == id {
			return i
		}
	}
	return len(builtinPluginIDs)
}

func (m *Manager) setRuntime(id string, rt *runtimeState) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runtimes[id] = rt
}

func (m *Manager) runtimeFor(id string) runtimeState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt := m.runtimes[id]; rt != nil {
		return *rt
	}
	return runtimeState{}
}

// bootRow boots one installed plugin row. Failures never abort New.
func (m *Manager) bootRow(ctx context.Context, row sqlcgen.Plugin) {
	if row.Enabled == 0 {
		m.setRuntime(row.ID, &runtimeState{status: statusDisabled})
		return
	}
	var rt *runtimeState
	if isBuiltinRow(row) {
		rt = m.bootBuiltin(ctx, row)
	} else {
		rt = m.bootExternal(ctx, row)
	}
	m.setRuntime(row.ID, rt)
}

func (m *Manager) bootFailure(id, status, message string) *runtimeState {
	m.hooks.logf("pluginmgr: plugin %q failed to start (%s): %s", id, status, message)
	return &runtimeState{status: status, errMsg: message}
}

func (m *Manager) bootBuiltin(ctx context.Context, row sqlcgen.Plugin) *runtimeState {
	if !isBuiltinPluginID(row.ID) {
		return m.bootFailure(row.ID, statusError, "unsupported built-in plugin")
	}
	executable, err := m.hooks.executable()
	if err != nil {
		return m.bootFailure(row.ID, statusError, fmt.Sprintf("resolving host executable: %v", err))
	}
	host, err := m.hooks.open(ctx, pluginhost.Options{
		Path:        executable,
		Args:        []string{"plugin", row.ID},
		Env:         minimalPluginEnv(),
		Config:      m.builtinConfigSupplier(row.ID),
		CallTimeout: pluginCallTimeout,
	})
	if err != nil {
		return m.bootFailure(row.ID, statusError, fmt.Sprintf("starting plugin: %v", err))
	}
	if err := verifyIdentity(row, host); err != nil {
		_ = host.Close()
		return m.bootFailure(row.ID, statusError, err.Error())
	}
	if err := m.verifyCapabilities(row, host); err != nil {
		_ = host.Close()
		return m.bootFailure(row.ID, statusError, err.Error())
	}
	return &runtimeState{host: host}
}

func (m *Manager) bootExternal(ctx context.Context, row sqlcgen.Plugin) *runtimeState {
	pluginDir := filepath.Join(m.dir, row.ID)
	manifestPath := filepath.Join(pluginDir, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return m.bootFailure(row.ID, statusMissing, fmt.Sprintf("manifest.json not found: %s", manifestPath))
		}
		return m.bootFailure(row.ID, statusError, fmt.Sprintf("reading manifest.json: %v", err))
	}
	manifest, err := parseManifest(data, row.ID)
	if err != nil {
		return m.bootFailure(row.ID, statusIntegrityFailed, fmt.Sprintf("manifest is no longer valid: %v", err))
	}
	canonical, err := manifest.canonicalJSON()
	if err != nil {
		return m.bootFailure(row.ID, statusError, err.Error())
	}
	if canonical != row.ManifestJson {
		return m.bootFailure(row.ID, statusIntegrityFailed, "manifest.json changed since installation")
	}
	binaryPath, err := resolveBinary(pluginDir, manifest.Binary)
	if err != nil {
		status := statusError
		switch {
		case errors.Is(err, os.ErrNotExist):
			status = statusMissing
		case errors.Is(err, errBinaryEscapes):
			status = statusIntegrityFailed
		}
		return m.bootFailure(row.ID, status, err.Error())
	}
	checksum, err := checksumFile(binaryPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return m.bootFailure(row.ID, statusMissing, err.Error())
		}
		return m.bootFailure(row.ID, statusError, fmt.Sprintf("hashing binary: %v", err))
	}
	if checksum != row.BinarySha256 {
		return m.bootFailure(row.ID, statusIntegrityFailed,
			fmt.Sprintf("binary checksum mismatch: pinned %s, computed %s", row.BinarySha256, checksum))
	}
	permissions := decodePermissions(row.PermissionsJson)
	supplier := m.externalConfigSupplier(row.ID, manifest.Config, hasGrantedPermission(permissions, permissionSecrets))
	host, err := m.hooks.open(ctx, pluginhost.Options{
		Path:        binaryPath,
		Args:        manifest.Args,
		Env:         minimalPluginEnv(),
		Config:      supplier,
		CallTimeout: pluginCallTimeout,
	})
	if err != nil {
		return m.bootFailure(row.ID, statusError, fmt.Sprintf("starting plugin: %v", err))
	}
	if err := verifyIdentity(row, host); err != nil {
		_ = host.Close()
		return m.bootFailure(row.ID, statusError, err.Error())
	}
	if err := m.verifyCapabilities(row, host); err != nil {
		_ = host.Close()
		return m.bootFailure(row.ID, statusError, err.Error())
	}
	return &runtimeState{host: host}
}

// verifyIdentity enforces that the initialize handshake names the pinned plugin
// id. The value is trimmed first; an empty name always counts as a mismatch.
// This blocks a plugin from claiming another provider identity (for example
// "tmdb") while pinned under a different id.
func verifyIdentity(row sqlcgen.Plugin, host pluginhost.Host) error {
	name := strings.TrimSpace(host.Info().Name)
	if name == "" || name != row.ID {
		return fmt.Errorf("initialize name %q does not match pinned id %q", name, row.ID)
	}
	return nil
}

// verifyCapabilities enforces that the capabilities advertised in the
// initialize handshake are a subset of the capabilities pinned in the
// installed row.
func (m *Manager) verifyCapabilities(row sqlcgen.Plugin, host pluginhost.Host) error {
	stored := decodeCapabilities(row.CapabilitiesJson)
	allowed := make(map[string]bool, len(stored))
	for _, capability := range stored {
		allowed[capability] = true
	}
	var extra []string
	for _, capability := range host.Capabilities() {
		if !allowed[capability] {
			extra = append(extra, capability)
		}
	}
	if len(extra) > 0 {
		return fmt.Errorf("capabilities %v are not declared by the installed manifest", extra)
	}
	return nil
}

// minimalPluginEnv copies only the allowlisted non-secret environment variables
// to the child. It never includes MYMEDIADB_* variables and is always non-nil
// so plugin.Client does not fall back to inheriting os.Environ().
func minimalPluginEnv() []string {
	keys := []string{
		"PATH", "HOME", "TZ", "TMPDIR",
		"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ALL_PROXY",
		"https_proxy", "http_proxy", "no_proxy", "all_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR",
	}
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// applyRuntimeStatus maps the persisted row plus boot runtime state to the API
// summary status fields.
func applyRuntimeStatus(summary *pluginapi.Summary, row sqlcgen.Plugin, rt runtimeState) {
	if row.Enabled == 0 {
		summary.Status = statusDisabled
		return
	}
	if rt.host != nil {
		st := rt.host.Status()
		switch st.State {
		case plugin.StateRunning:
			summary.Status = statusRunning
		default:
			summary.Status = statusStopped
		}
		summary.Restarts = st.Restarts
		summary.LastError = st.LastError
		if !st.StartedAt.IsZero() {
			summary.StartedAt = st.StartedAt.UTC().Format(time.RFC3339)
		}
		return
	}
	if rt.status != "" && rt.status != statusDisabled {
		summary.Status = rt.status
		if rt.errMsg != "" {
			summary.Error = rt.errMsg
			summary.LastError = rt.errMsg
		}
		return
	}
	// Enabled in the database after boot (for example SetEnabled(true)): the
	// process starts on the next restart.
	summary.Status = statusStopped
}

// Providers returns the successfully opened plugin hosts: built-in plugins in
// canonical order (tmdb, fanarttv), then external plugins sorted by id.
func (m *Manager) Providers() []provider.Provider {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return []provider.Provider{}
	}
	type hosted struct {
		id      string
		builtin bool
		host    pluginhost.Host
	}
	hosts := make([]hosted, 0, len(m.runtimes))
	for id, rt := range m.runtimes {
		if rt == nil || rt.host == nil {
			continue
		}
		hosts = append(hosts, hosted{id: id, builtin: isBuiltinPluginID(id), host: rt.host})
	}
	m.mu.Unlock()
	sort.Slice(hosts, func(i, j int) bool {
		if hosts[i].builtin != hosts[j].builtin {
			return hosts[i].builtin
		}
		if hosts[i].builtin {
			return builtinRank(hosts[i].id) < builtinRank(hosts[j].id)
		}
		return hosts[i].id < hosts[j].id
	})
	out := make([]provider.Provider, 0, len(hosts))
	for _, item := range hosts {
		out = append(out, item.host)
	}
	return out
}

// Close closes every opened plugin host. It is idempotent; errors are collected
// while the remaining hosts are still closed.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	ids := make([]string, 0, len(m.runtimes))
	hosts := make(map[string]pluginhost.Host, len(m.runtimes))
	for id, rt := range m.runtimes {
		if rt == nil || rt.host == nil {
			continue
		}
		ids = append(ids, id)
		hosts[id] = rt.host
	}
	m.mu.Unlock()
	sort.Strings(ids)
	var errs []error
	for _, id := range ids {
		if err := hosts[id].Close(); err != nil {
			errs = append(errs, fmt.Errorf("closing plugin %q: %w", id, err))
		}
	}
	return errors.Join(errs...)
}
