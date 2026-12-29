package pluginmgr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
)

// discoveredEntry is the result of scanning one directory under the plugins
// directory. Valid entries are installable; invalid entries are surfaced in the
// listing with status "invalid" while never offering installation.
type discoveredEntry struct {
	ID           string
	manifest     manifest
	ManifestJSON string
	Checksum     string
	Valid        bool
	Error        string
	Err          error
}

func invalidDiscoveredEntry(id string, err error) discoveredEntry {
	return discoveredEntry{ID: id, Valid: false, Err: err, Error: err.Error()}
}

// scanPlugins scans the plugins directory on every call (ADR-0062: discovery
// is the directory, not a cache). Hidden and unrelated directories without a
// manifest.json are ignored; a directory with a broken manifest or binary is
// returned as an invalid entry.
func (m *Manager) scanPlugins() ([]discoveredEntry, error) {
	dirEntries, err := os.ReadDir(m.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []discoveredEntry{}, nil
		}
		return nil, fmt.Errorf("pluginmgr: scanning plugins directory %q: %w", m.dir, err)
	}
	out := make([]discoveredEntry, 0, len(dirEntries))
	for _, dirEntry := range dirEntries {
		name := dirEntry.Name()
		if strings.HasPrefix(name, ".") || !dirEntry.IsDir() {
			continue
		}
		pluginDir := filepath.Join(m.dir, name)
		manifestPath := filepath.Join(pluginDir, "manifest.json")
		data, err := os.ReadFile(manifestPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			out = append(out, invalidDiscoveredEntry(name,
				fmt.Errorf("%w: reading manifest.json: %v", pluginapi.ErrInvalid, err)))
			continue
		}
		manifest, err := parseManifest(data, name)
		if err != nil {
			out = append(out, invalidDiscoveredEntry(name, err))
			continue
		}
		canonical, err := manifest.canonicalJSON()
		if err != nil {
			out = append(out, invalidDiscoveredEntry(name,
				fmt.Errorf("%w: %v", pluginapi.ErrInvalid, err)))
			continue
		}
		binaryPath, err := resolveBinary(pluginDir, manifest.Binary)
		if err != nil {
			out = append(out, invalidDiscoveredEntry(name,
				fmt.Errorf("%w: %v", pluginapi.ErrInvalid, err)))
			continue
		}
		checksum, err := checksumFile(binaryPath)
		if err != nil {
			out = append(out, invalidDiscoveredEntry(name,
				fmt.Errorf("%w: hashing binary: %v", pluginapi.ErrInvalid, err)))
			continue
		}
		out = append(out, discoveredEntry{
			ID:           name,
			manifest:     manifest,
			ManifestJSON: canonical,
			Checksum:     checksum,
			Valid:        true,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// summaryForDiscovered builds the listing item of a discovered or invalid
// directory that has no installed row.
func summaryForDiscovered(entry discoveredEntry) pluginapi.Summary {
	summary := pluginapi.Summary{
		ID:           entry.ID,
		Installed:    false,
		Enabled:      false,
		Capabilities: make([]string, 0),
		Permissions:  make([]pluginapi.Permission, 0),
	}
	if !entry.Valid {
		summary.Status = statusInvalid
		summary.Error = entry.Error
		return summary
	}
	summary.Name = entry.manifest.Name
	summary.Description = entry.manifest.Description
	summary.Version = entry.manifest.Version
	summary.Protocol = entry.manifest.Protocol
	summary.Status = statusDiscovered
	summary.Checksum = entry.Checksum
	summary.Capabilities = append(summary.Capabilities, entry.manifest.Capabilities...)
	summary.Permissions = permissionsFromManifest(entry.manifest.Permissions, false)
	summary.Configured = externalConfigured(entry.manifest, map[string]string{})
	return summary
}

// optionsToAPI maps manifest options to the pluginapi shape.
func optionsToAPI(options []manifestOption) []pluginapi.Option {
	if len(options) == 0 {
		return nil
	}
	out := make([]pluginapi.Option, 0, len(options))
	for _, option := range options {
		out = append(out, pluginapi.Option{Value: option.Value, Label: option.Label})
	}
	return out
}

// externalConfigFields builds the config field list of an external plugin from
// its manifest snapshot and stored values. Secrets never carry Value.
func externalConfigFields(manifest manifest, values map[string]string) []pluginapi.ConfigField {
	out := make([]pluginapi.ConfigField, 0, len(manifest.Config))
	for _, field := range manifest.Config {
		raw, ok := values[field.Name]
		defined := ok && raw != ""
		configField := pluginapi.ConfigField{
			Name:        field.Name,
			Label:       field.Label,
			Type:        field.Type,
			Required:    field.Required,
			Help:        field.Help,
			Placeholder: field.Placeholder,
			Options:     optionsToAPI(field.Options),
			Defined:     defined,
		}
		if defined {
			configField.Source = "database"
			if field.Type != fieldTypeSecret {
				value := raw
				configField.Value = &value
			}
		}
		out = append(out, configField)
	}
	return out
}

// externalConfigured reports whether every required config field has a
// non-empty stored value.
func externalConfigured(manifest manifest, values map[string]string) bool {
	for _, field := range manifest.Config {
		if !field.Required {
			continue
		}
		value, ok := values[field.Name]
		if !ok || value == "" {
			return false
		}
	}
	return true
}
