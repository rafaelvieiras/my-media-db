package pluginmgr

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/integration"
	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdb"
	"github.com/rafaelvieiras/my-media-db/internal/provider/tmdbplugin"
)

// builtinManifestPermissions is the permission set declared by the built-in
// TMDB plugin: it makes outbound network requests and needs its credential.
func builtinManifestPermissions() []manifestPermission {
	return []manifestPermission{
		{
			Name:        permissionNetwork,
			Description: "Makes outbound network requests to the TMDB API.",
		},
		{
			Name:        permissionSecrets,
			Description: "Receives secret configuration values such as API credentials.",
		},
	}
}

// builtinManifest derives the manifest snapshot of the built-in TMDB plugin
// from the TMDB integration descriptor, so its config schema and labels stay
// identical to the legacy Integrations screen.
func builtinManifest(version string) manifest {
	descriptor := tmdb.NovoDescriptorIntegracao()
	campos := descriptor.Campos()
	fields := make([]manifestConfig, 0, len(campos))
	for _, campo := range campos {
		field := manifestConfig{
			Name:        campo.Nome,
			Label:       campo.Label,
			Type:        string(campo.Tipo),
			Required:    campo.Obrigatorio,
			Help:        campo.Ajuda,
			Placeholder: campo.Placeholder,
		}
		for _, option := range campo.Opcoes {
			field.Options = append(field.Options, manifestOption{Value: option.Valor, Label: option.Label})
		}
		fields = append(fields, field)
	}
	manifest := manifest{
		Schema:       manifestSchemaVersion,
		ID:           builtinTMDBID,
		Name:         descriptor.Nome(),
		Description:  descriptor.Descricao(),
		Version:      version,
		Protocol:     manifestProtocolVersion,
		Binary:       "",
		Capabilities: append([]string{}, tmdbplugin.Capabilities()...),
		Permissions:  builtinManifestPermissions(),
		Config:       fields,
	}
	manifest.normalize()
	return manifest
}

// builtinConfigFields maps the TMDB descriptor fields through the integration
// resolver (environment wins over integration_config, ADR-0056). Secrets never
// carry Value.
func (m *Manager) builtinConfigFields(ctx context.Context) []pluginapi.ConfigField {
	descriptor := tmdb.NovoDescriptorIntegracao()
	campos := descriptor.Campos()
	out := make([]pluginapi.ConfigField, 0, len(campos))
	for _, campo := range campos {
		situacao := m.resolver.Situacao(ctx, descriptor.Slug(), campo)
		field := pluginapi.ConfigField{
			Name:            campo.Nome,
			Label:           campo.Label,
			Type:            string(campo.Tipo),
			Required:        campo.Obrigatorio,
			Help:            campo.Ajuda,
			Placeholder:     campo.Placeholder,
			Defined:         situacao.Definido(),
			OverriddenByEnv: situacao.SobrescritoPeloAmbiente(),
		}
		for _, option := range campo.Opcoes {
			field.Options = append(field.Options, pluginapi.Option{Value: option.Valor, Label: option.Label})
		}
		if field.Defined {
			switch situacao.Origem {
			case "env":
				field.Source = "env"
			case "banco":
				field.Source = "database"
			}
		}
		if field.Defined && campo.Tipo != integration.TipoSegredo {
			value := situacao.Valor
			field.Value = &value
		}
		out = append(out, field)
	}
	return out
}

// putBuiltinConfig applies a partial update to integration_config under the
// TMDB slug with the same merge semantics as the Integrations PUT handler
// (nil removes a key; absent keys stay untouched), validating keys against the
// TMDB descriptor. The read-merge-write runs in one transaction so concurrent
// partial updates cannot lose each other's keys.
func (m *Manager) putBuiltinConfig(ctx context.Context, row sqlcgen.Plugin, values map[string]*string) error {
	descriptor := tmdb.NovoDescriptorIntegracao()
	valid := make(map[string]bool)
	for _, campo := range descriptor.Campos() {
		valid[campo.Nome] = true
	}
	for name := range values {
		if !valid[name] {
			return fmt.Errorf("%w: unknown config field %q for plugin %q", pluginapi.ErrInvalid, name, row.ID)
		}
	}
	return m.withWriteTx(ctx, func(q *sqlcgen.Queries) error {
		current := map[string]string{}
		configRow, err := q.ObterIntegrationConfig(ctx, descriptor.Slug())
		switch {
		case err == nil && configRow.ValuesJson != "":
			var parsed map[string]string
			if unmarshalErr := json.Unmarshal([]byte(configRow.ValuesJson), &parsed); unmarshalErr == nil && parsed != nil {
				current = parsed
			}
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("pluginmgr: reading integration config %q: %w", descriptor.Slug(), err)
		}
		for name, value := range values {
			if value == nil {
				delete(current, name)
			} else {
				current[name] = *value
			}
		}
		raw, err := json.Marshal(current)
		if err != nil {
			return fmt.Errorf("pluginmgr: encoding integration config %q: %w", descriptor.Slug(), err)
		}
		if _, err := q.UpsertIntegrationConfig(ctx, sqlcgen.UpsertIntegrationConfigParams{
			Slug:       descriptor.Slug(),
			ValuesJson: string(raw),
		}); err != nil {
			return fmt.Errorf("pluginmgr: writing integration config %q: %w", descriptor.Slug(), err)
		}
		return nil
	})
}

// putExternalConfig validates keys against the stored manifest and merges the
// partial update into plugin_config.values_json inside a single transaction,
// so concurrent partial updates cannot lose each other's keys.
func (m *Manager) putExternalConfig(ctx context.Context, row sqlcgen.Plugin, manifest manifest, values map[string]*string) error {
	valid := make(map[string]bool, len(manifest.Config))
	for _, field := range manifest.Config {
		valid[field.Name] = true
	}
	for name := range values {
		if !valid[name] {
			return fmt.Errorf("%w: unknown config field %q for plugin %q", pluginapi.ErrInvalid, name, row.ID)
		}
	}
	return m.withWriteTx(ctx, func(q *sqlcgen.Queries) error {
		current := map[string]string{}
		configRow, err := q.GetPluginConfig(ctx, row.ID)
		switch {
		case err == nil && configRow.ValuesJson != "":
			var parsed map[string]string
			if unmarshalErr := json.Unmarshal([]byte(configRow.ValuesJson), &parsed); unmarshalErr == nil && parsed != nil {
				current = parsed
			}
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("pluginmgr: reading config for plugin %q: %w", row.ID, err)
		}
		for name, value := range values {
			if value == nil {
				delete(current, name)
			} else {
				current[name] = *value
			}
		}
		raw, err := json.Marshal(current)
		if err != nil {
			return fmt.Errorf("pluginmgr: encoding config for plugin %q: %w", row.ID, err)
		}
		if _, err := q.UpsertPluginConfig(ctx, sqlcgen.UpsertPluginConfigParams{
			PluginID:   row.ID,
			ValuesJson: string(raw),
		}); err != nil {
			return fmt.Errorf("pluginmgr: writing config for plugin %q: %w", row.ID, err)
		}
		return nil
	})
}

// builtinConfigSupplier returns the live config supplier of the built-in TMDB
// plugin. It resolves the credential on every call through the integration
// resolver (environment first, integration_config second) and emits the exact
// tmdbplugin.Config JSON shape (both keys always present).
func (m *Manager) builtinConfigSupplier() func() json.RawMessage {
	descriptor := tmdb.NovoDescriptorIntegracao()
	return func() json.RawMessage {
		effective := m.resolver.Valores(context.Background(), descriptor.Slug(), descriptor.Campos())
		raw, err := json.Marshal(tmdbplugin.Config{
			Token:  effective["token"],
			APIKey: effective["api_key"],
		})
		if err != nil {
			return nil
		}
		return raw
	}
}

// externalConfigSupplier returns the live config supplier of an external
// plugin. On every call it reads plugin_config and emits a JSON object with
// every declared config field; secret fields are omitted entirely unless the
// plugin was granted the "secrets" permission. Values are never logged.
func (m *Manager) externalConfigSupplier(id string, fields []manifestConfig, secretsGranted bool) func() json.RawMessage {
	return func() json.RawMessage {
		values := map[string]string{}
		row, err := m.readQ().GetPluginConfig(context.Background(), id)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				m.hooks.logf("pluginmgr: reading config for plugin %q: %v", id, err)
			}
		} else if row.ValuesJson != "" {
			var parsed map[string]string
			if unmarshalErr := json.Unmarshal([]byte(row.ValuesJson), &parsed); unmarshalErr != nil {
				m.hooks.logf("pluginmgr: stored config for plugin %q is invalid JSON", id)
			} else if parsed != nil {
				values = parsed
			}
		}
		object := make(map[string]string, len(fields))
		for _, field := range fields {
			if field.Type == fieldTypeSecret && !secretsGranted {
				continue
			}
			object[field.Name] = values[field.Name]
		}
		raw, err := json.Marshal(object)
		if err != nil {
			return nil
		}
		return raw
	}
}
