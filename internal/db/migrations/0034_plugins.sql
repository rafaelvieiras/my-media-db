-- Plugin management (ADR-0062): installed plugins, their pinned binary
-- checksum and declared permissions, and per-plugin config for external
-- plugins. Built-in plugins (tmdb) also have a row here so the enabled state is
-- managed in the database instead of an environment flag.

-- +goose Up
CREATE TABLE plugin (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    version TEXT NOT NULL DEFAULT '',
    protocol INTEGER NOT NULL DEFAULT 1,
    manifest_json TEXT NOT NULL DEFAULT '{}',
    binary_path TEXT NOT NULL DEFAULT '',
    binary_sha256 TEXT NOT NULL DEFAULT '',
    capabilities_json TEXT NOT NULL DEFAULT '[]',
    permissions_json TEXT NOT NULL DEFAULT '[]',
    enabled INTEGER NOT NULL DEFAULT 0,
    builtin INTEGER NOT NULL DEFAULT 0,
    installed_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE plugin_config (
    plugin_id TEXT PRIMARY KEY REFERENCES plugin(id) ON DELETE CASCADE,
    values_json TEXT NOT NULL DEFAULT '{}',
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

-- +goose Down
DROP TABLE plugin_config;
DROP TABLE plugin;
