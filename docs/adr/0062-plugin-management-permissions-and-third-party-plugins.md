# ADR-0062 — Plugin management, declared permissions, and third-party plugins

- **Status:** accepted (2026-12-29); extended and amended in part by
  [ADR-0063](0063-tmdb-and-fanart-tv-are-bundled-plugins.md) (two bundled
  plugins, artwork capability, legacy fanart.tv removed; decision 7's
  `MYMEDIADB_TMDB_PLUGIN` bootstrap seed is removed)
- **Date:** 2026-12-29
- **Agenda:** plugin management, third-party plugins
- **Spec:** [07-enrichment-and-providers](../07-enrichment-and-providers.md), [10-users-and-permissions](../10-users-and-permissions.md)

## Context

ADR-0061 built the stdio JSON-RPC contract, the host and the bundled TMDB
plugin, but explicitly left out a plugin manager, third-party binaries and
hot-swap. A plugin was one process selected by an environment variable; adding
or removing one meant editing the container template and recreating the
container. The next step is to let an operator install and remove plugins that
are not part of this repository, one isolated process per plugin, with an
explicit permission model and a management screen.

The security research behind the decision:

- **Grafana** verifies every plugin's signature at startup; an unsigned plugin
  is neither loaded nor started. Development can opt into unsigned plugins
  explicitly. Integrity is a load-time gate, not a promise that the plugin is
  harmless.
- **HashiCorp Vault** runs external plugins as separate processes: a plugin
  crash cannot crash Vault, plugins are registered manually by an operator, and
  Vault checks the plugin artifact's SHA-256 against the registered sum before
  starting it.
- **HashiCorp go-plugin** has the same subprocess-plus-RPC model with an
  optional `SecureConfig` checksum and optional mTLS; its documentation states
  that the host process must be secured because the plugin is still code
  running as the same OS user.
- **Android's permission model** shows the useful split: the plugin declares
  what it needs, the operator grants it, and the platform enforces what it
  can. A declaration the platform cannot enforce must still be shown as
  consent, not sold as a sandbox.
- **Linux Landlock** is the realistic unprivileged sandbox for a child process
  without root: filesystem allowlists and, from ABI 4, TCP port rules. It is a
  kernel feature and can be disabled in a build: a probe on the target
  deployment kernel returned `ENOSYS`, so a hard dependency on Landlock would
  make third-party plugins unusable there. It also cannot restrict every
  syscall or path (inherited file descriptors, abstract sockets, and many
  operations are outside its scope).
- **OS identity is shared today:** the application runs as a non-root uid
  inside one container and has no root helper to launch plugins under a
  different uid. A plugin can therefore read the database and the library if
  it is malicious. No manifest permission can change that inside this
  architecture.

## Decision

1. **Third-party plugins are supported from a directory.** External plugins
   live under `<data>/plugins/<id>/` (default next to the database, overridable
   with `MYMEDIADB_PLUGINS_DIR`), each with a `manifest.json` and a binary
   inside that directory. A built-in plugin is compiled into the binary
   (`tmdb` today) and never needs a directory. A plugin id is a lowercase slug;
   external manifests cannot shadow built-in ids (reserved: `tmdb`, `tvdb`,
   `fanarttv`, `musicbrainz`, `acoustid`) and must return a handshake name equal
   to the pinned id.
2. **One OS process per plugin.** Every enabled plugin gets its own child from
   `internal/plugin`/`internal/provider/pluginhost`; a crash fails only that
   plugin and never the server. Plugin failure at boot does not abort the
   boot: the plugin is recorded as `error` and skipped; the bundled TMDB falls
   back to the in-process client so search stays available.
3. **Manifest schema 1.** `manifest.json` carries `schema`, `id`, `name`,
   `description`, `version`, `protocol` (1), `binary` (relative path inside the
   plugin directory), optional `args`, `capabilities` (a subset of the
   provider wire capabilities; core provider methods are implicit),
   `permissions` (declared permission names plus descriptions) and `config`
   (field schema: `name`, `label`, `type` in `text|secret|select|bool|number|multi`,
   `required`, `help`, `placeholder`, `options`). Unknown permission names,
   unknown capabilities, paths that escape the plugin directory, duplicate
   field names, and `secret` fields without the `secrets` permission are
   invalid manifests. The handshake's capability list must be a subset of the
   manifest's.
4. **Permissions are declared by the plugin and granted by the admin.**
   - `secrets`: required for `secret` config fields. The host sends secret
     values to the plugin only when this permission is granted; otherwise the
     field is omitted from `configure`.
   - `network`: the plugin declares that it makes outbound network requests.
     The host shows it to the admin as a consent item. It is not enforced by
     the kernel in this phase (no Landlock dependency; the target kernel has
     it disabled); pretending otherwise is forbidden.
   - Capabilities are permissions too: the manifest caps the optional provider
     interfaces the host facade will expose.
   - Plugin management actions (install, uninstall, enable, disable, config,
     restart) belong to the admin. The application has no user accounts yet
     ([10](../10-users-and-permissions.md)); until the user model lands, the
     operator of the single-operator instance is the admin and the routes live
     behind the same surface as every other write route. The API contract is
     ready to receive the `admin` scope without a shape change.
5. **Install is an explicit admin trust decision with a checksum pin.**
   Discovery scans the directory and lists valid manifests as `discovered`
   without running them. Installing validates the manifest, pins the binary's
   SHA-256 and **grants all permissions the manifest declared** (the admin
   approves that list by clicking Install; there is no per-permission deny in
   this phase) in the database, and makes the plugin eligible to run. On every
   boot the hash is recomputed; a mismatch blocks the start
   (`integrity_failed`) until the admin installs/updates again (which re-pins
   the new hash and manifest). Uninstall removes the registration and
   its configuration and leaves the files on disk. There is no signature or
   PKI requirement in this phase; the pin detects silent replacement and
   corruption, not a malicious first install. Signatures and a public plugin
   catalog stay out of scope.
6. **Config is live; lifecycle changes need a restart.** Plugin credentials
   and settings follow ADR-0056: stored in the database (secrets never returned
   by the API, never in argv/env/logs) and pushed to the child through
   `configure` when their digest changes, so a config save applies without a
   restart. Installing, uninstalling, enabling or disabling changes the boot
   topology and therefore needs a restart. The bundled TMDB plugin keeps its
   credential in `integration_config` under slug `tmdb` (environment wins over
   the database), so the existing credential resolution and the ADR-0023 form
   schema are reused; external plugins store config in `plugin_config`.
7. **In-app restart replaces the container recreate.** The server exposes
   `POST /api/v1/system/restart` to the admin. The server writes `202`, asks the
   main loop to restart, drains HTTP, stops the queue/scheduler/watchers, closes
   the database and plugin children, and starts a fresh application instance in
   the same process. No Docker restart policy or manual container recreate is
   required. `MYMEDIADB_TMDB_PLUGIN=1` becomes a bootstrap seed: it sets the
   initial enabled state of the built-in `tmdb` row only when that row does not
   exist yet; after that the database is authoritative.
8. **The Plugins page replaces Integrations as the home for plugin config.**
   `/dashboard/plugins` lists installed and discovered plugins with status,
   permissions and configuration; `/dashboard/plugins/{id}` shows metadata,
   runtime state, permissions, config fields and actions. For the bundled TMDB
   plugin the config page is the old integration config page (same fields and
   storage). `/dashboard/integrations` becomes a legacy screen with a banner;
   no new integrations are added there. The remaining integrations are migrated
   to plugins later.
9. **Security posture is stated, not implied.** Plugins run with the
   application's OS user and can read what that user can read. The host
   restricts the RPC surface, declared capabilities, secret delivery and the
   environment passed to the child; it does not isolate the filesystem or
   network. The Plugins UI must warn the admin that installing a plugin means
   trusting its binary, show the declared permissions and checksum, and show
   the integrity failure if the binary changes. Landlock/seccomp or a separate
   container are future hardening, not a promise of this phase.

## Consequences

- Third-party providers can be added without changing this repository: drop a
  directory under `<data>/plugins`, install it from the Plugins page, enable it
  and restart from the application.
- The operator gets a visible inventory, live status, declared permissions,
  checksum pin and one-screen config for both bundled and external plugins.
- Enabled external providers enter both the search registry and the codec
  registry (ADR-0024), so cached payloads of a third-party source parse through
  the same plugin process. The bundled TMDB keeps the parse fallback of
  ADR-0061.
- New schema (migration 0034): `plugin` and `plugin_config` tables. The old
  integrations remain; TVDB, fanart.tv and AcoustID are still configured in
  the legacy screen and still run in-process.
- The plugin management and restart routes use the same surface as every other
  write route: unauthenticated in this phase because the app has no accounts
  yet. On an untrusted network the operator must put it behind the existing
  network boundary; the admin scope from [10](../10-users-and-permissions.md)
  will cover these routes when accounts land.
- Out of scope for this phase: signature verification or a plugin catalog,
  upload of archives from the browser, hot-swap without restart, OS-level
  sandboxing (Landlock/seccomp/separate uid/container), multi-user roles,
  horizontal plugin replicas.
- Related decisions: [ADR-0023](0023-integration-config-through-the-ui-wins-over-env.md),
  [ADR-0024](0024-external-cache-survives-without-a-live-provider.md), [ADR-0056](0056-the-environment-wins-and-the-credential-is-live.md),
  [ADR-0061](0061-a-provider-can-run-as-a-bundled-stdio-plugin.md).
