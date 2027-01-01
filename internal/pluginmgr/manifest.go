// Package pluginmgr implements the plugin management contract of
// internal/pluginapi (ADR-0062, ADR-0063): manifest validation and discovery,
// installing and pinning external plugins, the built-in TMDB and fanart.tv
// plugin rows and configuration, live config suppliers, process boot and
// runtime status.
package pluginmgr

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

// manifest schema and protocol versions supported by this manager.
const (
	manifestSchemaVersion   = 1
	manifestProtocolVersion = 1
)

const (
	builtinTMDBID   = "tmdb"
	builtinFanartID = "fanarttv"
	builtinIMVDBID  = "imvdb"

	permissionNetwork = "network"
	permissionSecrets = "secrets"
)

const (
	fieldTypeText   = "text"
	fieldTypeSecret = "secret"
	fieldTypeSelect = "select"
	fieldTypeBool   = "bool"
	fieldTypeNumber = "number"
	fieldTypeMulti  = "multi"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// reservedPluginIDs cannot be used by external plugin manifests: they belong
// to the bundled plugins (tmdb, fanarttv) or to the in-process providers that
// share the same provider registries by name (tvdb, musicbrainz, acoustid).
// Allowing an external plugin with one of these ids would let it shadow or
// collide with a built-in provider identity.
var reservedPluginIDs = map[string]bool{
	builtinTMDBID:   true,
	builtinFanartID: true,
	builtinIMVDBID:  true,
	"tvdb":          true,
	"musicbrainz":   true,
	"acoustid":      true,
}

// builtinPluginIDs is the canonical built-in order: TMDB first, fanart.tv
// second. Providers() and manifest seeding use this order.
var builtinPluginIDs = []string{builtinTMDBID, builtinFanartID, builtinIMVDBID}

func isBuiltinPluginID(id string) bool {
	for _, builtin := range builtinPluginIDs {
		if id == builtin {
			return true
		}
	}
	return false
}

var knownPermissions = map[string]bool{
	permissionNetwork: true,
	permissionSecrets: true,
}

var knownFieldTypes = map[string]bool{
	fieldTypeText:   true,
	fieldTypeSecret: true,
	fieldTypeSelect: true,
	fieldTypeBool:   true,
	fieldTypeNumber: true,
	fieldTypeMulti:  true,
}

var knownCapabilities = map[string]bool{
	pluginwire.CapabilityCollection:        true,
	pluginwire.CapabilityAlternativeTitles: true,
	pluginwire.CapabilitySeries:            true,
	pluginwire.CapabilitySeriesRich:        true,
	pluginwire.CapabilityTvdbCross:         true,
	pluginwire.CapabilitySimilar:           true,
	pluginwire.CapabilityPerson:            true,
	pluginwire.CapabilityIDResolver:        true,
	pluginwire.CapabilityArtwork:           true,
	pluginwire.CapabilityLibraryType:       true,
	pluginwire.CapabilityEntityType:        true,
}

// manifest is the parsed manifest.json of a plugin. The same shape is stored
// canonically in plugin.manifest_json so boot can compare the current file (and
// the built-in rows carry manifests derived from their descriptors).
type manifest struct {
	Schema       int                  `json:"schema"`
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Description  string               `json:"description"`
	Version      string               `json:"version"`
	Protocol     int                  `json:"protocol"`
	Binary       string               `json:"binary"`
	Args         []string             `json:"args,omitempty"`
	Capabilities []string             `json:"capabilities"`
	Permissions  []manifestPermission `json:"permissions"`
	Config       []manifestConfig     `json:"config"`
}

// manifestPermission is one permission declared by a plugin manifest.
type manifestPermission struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// manifestConfig is one config field of a plugin manifest.
type manifestConfig struct {
	Name        string           `json:"name"`
	Label       string           `json:"label"`
	Type        string           `json:"type"`
	Required    bool             `json:"required"`
	Help        string           `json:"help,omitempty"`
	Placeholder string           `json:"placeholder,omitempty"`
	Options     []manifestOption `json:"options,omitempty"`
}

// manifestOption is one alternative of a select/multi config field.
type manifestOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// normalize fills optional slices consistently so canonical JSON does not
// depend on whether the file wrote null, [] or omitted a field.
func (m *manifest) normalize() {
	if len(m.Args) == 0 {
		m.Args = nil
	}
	if m.Capabilities == nil {
		m.Capabilities = []string{}
	}
	if m.Permissions == nil {
		m.Permissions = []manifestPermission{}
	}
	if m.Config == nil {
		m.Config = []manifestConfig{}
	}
	for i := range m.Config {
		if len(m.Config[i].Options) == 0 {
			m.Config[i].Options = nil
		}
	}
}

// canonicalJSON returns the canonical JSON representation used for the stored
// manifest snapshot and for boot integrity comparison.
func (m manifest) canonicalJSON() (string, error) {
	canonical := m
	canonical.normalize()
	raw, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("encoding manifest: %w", err)
	}
	return string(raw), nil
}

// parseManifest decodes and validates a manifest.json for the plugin
// directory dirName. Every validation failure wraps pluginapi.ErrInvalid.
func parseManifest(data []byte, dirName string) (manifest, error) {
	var parsed manifest
	if err := json.Unmarshal(data, &parsed); err != nil {
		return manifest{}, fmt.Errorf("%w: decoding manifest.json: %v", pluginapi.ErrInvalid, err)
	}
	if err := validateManifest(&parsed, dirName); err != nil {
		return manifest{}, err
	}
	parsed.normalize()
	return parsed, nil
}

// validateManifest enforces the schema 1 manifest rules. It is separated from
// parsing so callers and tests can validate a programmatic manifest too.
func validateManifest(m *manifest, dirName string) error {
	if m.Schema != manifestSchemaVersion {
		return fmt.Errorf("%w: manifest schema must be %d, got %d", pluginapi.ErrInvalid, manifestSchemaVersion, m.Schema)
	}
	if !slugPattern.MatchString(m.ID) {
		return fmt.Errorf("%w: manifest id %q is not a valid lowercase slug", pluginapi.ErrInvalid, m.ID)
	}
	if m.ID != dirName {
		return fmt.Errorf("%w: manifest id %q does not match directory name %q", pluginapi.ErrInvalid, m.ID, dirName)
	}
	if reservedPluginIDs[m.ID] {
		return fmt.Errorf("%w: manifest id %q is reserved for a built-in or in-process provider", pluginapi.ErrInvalid, m.ID)
	}
	if m.Protocol != manifestProtocolVersion {
		return fmt.Errorf("%w: manifest protocol must be %d, got %d", pluginapi.ErrInvalid, manifestProtocolVersion, m.Protocol)
	}
	if err := validateBinaryPath(m.Binary); err != nil {
		return err
	}
	if err := validateCapabilities(m.Capabilities); err != nil {
		return err
	}
	declared, err := validatePermissions(m.Permissions)
	if err != nil {
		return err
	}
	return validateConfigFields(m.Config, declared[permissionSecrets])
}

func validateBinaryPath(rel string) error {
	if rel == "" {
		return fmt.Errorf("%w: manifest binary is required", pluginapi.ErrInvalid)
	}
	if filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return fmt.Errorf("%w: manifest binary %q must be a relative path", pluginapi.ErrInvalid, rel)
	}
	if strings.ContainsRune(rel, '\\') {
		return fmt.Errorf("%w: manifest binary %q must use forward slashes", pluginapi.ErrInvalid, rel)
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." {
			return fmt.Errorf("%w: manifest binary %q escapes the plugin directory", pluginapi.ErrInvalid, rel)
		}
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || cleaned == "" || cleaned == ".." || filepath.IsAbs(cleaned) ||
		strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: manifest binary %q escapes the plugin directory", pluginapi.ErrInvalid, rel)
	}
	return nil
}

func validateCapabilities(caps []string) error {
	seen := make(map[string]bool, len(caps))
	for _, capability := range caps {
		if !knownCapabilities[capability] {
			return fmt.Errorf("%w: unknown capability %q", pluginapi.ErrInvalid, capability)
		}
		if seen[capability] {
			return fmt.Errorf("%w: duplicate capability %q", pluginapi.ErrInvalid, capability)
		}
		seen[capability] = true
	}
	return nil
}

func validatePermissions(perms []manifestPermission) (map[string]bool, error) {
	seen := make(map[string]bool, len(perms))
	for _, permission := range perms {
		if !knownPermissions[permission.Name] {
			return nil, fmt.Errorf("%w: unknown permission %q", pluginapi.ErrInvalid, permission.Name)
		}
		if seen[permission.Name] {
			return nil, fmt.Errorf("%w: duplicate permission %q", pluginapi.ErrInvalid, permission.Name)
		}
		seen[permission.Name] = true
	}
	return seen, nil
}

func validateConfigFields(fields []manifestConfig, hasSecrets bool) error {
	names := make(map[string]bool, len(fields))
	for _, field := range fields {
		if field.Name == "" {
			return fmt.Errorf("%w: config field name is required", pluginapi.ErrInvalid)
		}
		if names[field.Name] {
			return fmt.Errorf("%w: duplicate config field %q", pluginapi.ErrInvalid, field.Name)
		}
		if !knownFieldTypes[field.Type] {
			return fmt.Errorf("%w: config field %q has unknown type %q", pluginapi.ErrInvalid, field.Name, field.Type)
		}
		if (field.Type == fieldTypeSelect || field.Type == fieldTypeMulti) && len(field.Options) == 0 {
			return fmt.Errorf("%w: config field %q of type %s requires options", pluginapi.ErrInvalid, field.Name, field.Type)
		}
		if field.Type == fieldTypeSecret && !hasSecrets {
			return fmt.Errorf("%w: secret config field %q requires the %q permission", pluginapi.ErrInvalid, field.Name, permissionSecrets)
		}
		names[field.Name] = true
	}
	return nil
}

// errBinaryEscapes marks a binary path that resolves outside the plugin
// directory (lexically or through a symlink). Boot maps it to integrity_failed.
var errBinaryEscapes = errors.New("binary path escapes plugin directory")

// resolveBinary validates that rel stays inside pluginDir, resolves symlinks,
// and checks that the target exists, is a regular file and is executable. It
// returns the absolute path of the resolved binary.
func resolveBinary(pluginDir, rel string) (string, error) {
	if err := validateBinaryPath(rel); err != nil {
		return "", err
	}
	rootAbs, err := filepath.Abs(pluginDir)
	if err != nil {
		return "", fmt.Errorf("resolving plugin directory: %w", err)
	}
	candidate := filepath.Join(rootAbs, filepath.FromSlash(rel))
	relCheck, err := filepath.Rel(rootAbs, candidate)
	if err != nil || relCheck == "." || relCheck == ".." ||
		strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return "", fmt.Errorf("%w: %q", errBinaryEscapes, rel)
	}
	realRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", fmt.Errorf("resolving plugin directory: %w", err)
	}
	realCandidate, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("binary %q not found: %w", rel, os.ErrNotExist)
		}
		return "", fmt.Errorf("resolving binary %q: %w", rel, err)
	}
	realRel, err := filepath.Rel(realRoot, realCandidate)
	if err != nil || realRel == "." || realRel == ".." ||
		strings.HasPrefix(realRel, ".."+string(filepath.Separator)) || filepath.IsAbs(realRel) {
		return "", fmt.Errorf("%w: %q resolves outside the plugin directory", errBinaryEscapes, rel)
	}
	info, err := os.Stat(realCandidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("binary %q not found: %w", rel, os.ErrNotExist)
		}
		return "", fmt.Errorf("inspecting binary %q: %w", rel, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("binary %q is a directory", rel)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("binary %q is not a regular file", rel)
	}
	if info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("binary %q is not executable", rel)
	}
	return realCandidate, nil
}

// checksumFile returns the lowercase hex SHA-256 of the file at path.
func checksumFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// permissionsFromManifest converts declared manifest permissions to the API
// shape. Every permission is either granted or not, uniformly.
func permissionsFromManifest(decls []manifestPermission, granted bool) []pluginapi.Permission {
	out := make([]pluginapi.Permission, 0, len(decls))
	for _, decl := range decls {
		out = append(out, pluginapi.Permission{
			Name:        decl.Name,
			Description: decl.Description,
			Granted:     granted,
		})
	}
	return out
}

func decodePermissions(raw string) []pluginapi.Permission {
	out := make([]pluginapi.Permission, 0)
	if raw == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return make([]pluginapi.Permission, 0)
	}
	return out
}

func decodeCapabilities(raw string) []string {
	out := make([]string, 0)
	if raw == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return make([]string, 0)
	}
	return out
}

func hasGrantedPermission(perms []pluginapi.Permission, name string) bool {
	for _, permission := range perms {
		if permission.Name == name && permission.Granted {
			return true
		}
	}
	return false
}
