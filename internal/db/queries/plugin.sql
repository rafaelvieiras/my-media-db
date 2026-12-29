-- Access to plugin management tables (ADR-0062). ASCII only (sqlc v1.31
-- corrupts accents in query files). A plugin row holds the admin-approved
-- metadata snapshot (manifest, pinned checksum, granted permissions); the
-- runtime state is in memory and the config of an external plugin lives in
-- plugin_config (the built-in TMDB keeps using integration_config).

-- name: ListPlugins :many
SELECT id, name, description, version, protocol, manifest_json, binary_path,
       binary_sha256, capabilities_json, permissions_json, enabled, builtin,
       installed_at, updated_at
FROM plugin
ORDER BY id;

-- name: GetPlugin :one
SELECT id, name, description, version, protocol, manifest_json, binary_path,
       binary_sha256, capabilities_json, permissions_json, enabled, builtin,
       installed_at, updated_at
FROM plugin
WHERE id = ?;

-- name: UpsertPlugin :one
INSERT INTO plugin (
    id, name, description, version, protocol, manifest_json, binary_path,
    binary_sha256, capabilities_json, permissions_json, enabled, builtin
) VALUES (
    ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
)
ON CONFLICT (id) DO UPDATE SET
    name = excluded.name,
    description = excluded.description,
    version = excluded.version,
    protocol = excluded.protocol,
    manifest_json = excluded.manifest_json,
    binary_path = excluded.binary_path,
    binary_sha256 = excluded.binary_sha256,
    capabilities_json = excluded.capabilities_json,
    permissions_json = excluded.permissions_json,
    enabled = excluded.enabled,
    builtin = excluded.builtin,
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
RETURNING id, name, description, version, protocol, manifest_json, binary_path,
          binary_sha256, capabilities_json, permissions_json, enabled, builtin,
          installed_at, updated_at;

-- name: SetPluginEnabled :one
UPDATE plugin
SET enabled = ?,
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE id = ?
RETURNING id, name, description, version, protocol, manifest_json, binary_path,
          binary_sha256, capabilities_json, permissions_json, enabled, builtin,
          installed_at, updated_at;

-- name: DeletePlugin :execrows
DELETE FROM plugin
WHERE id = ?;

-- name: GetPluginConfig :one
SELECT plugin_id, values_json, updated_at
FROM plugin_config
WHERE plugin_id = ?;

-- name: UpsertPluginConfig :one
INSERT INTO plugin_config (
    plugin_id, values_json
) VALUES (
    ?, ?
)
ON CONFLICT (plugin_id) DO UPDATE SET
    values_json = excluded.values_json,
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
RETURNING plugin_id, values_json, updated_at;

-- name: DeletePluginConfig :exec
DELETE FROM plugin_config
WHERE plugin_id = ?;
