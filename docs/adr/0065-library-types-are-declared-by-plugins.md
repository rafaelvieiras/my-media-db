# 0065 — Library types are declared by plugins

- **Status:** Accepted
- **Date:** 2026-12-31

## Context

The plugin protocol only covers metadata and artwork providers. The scanner and
library registration still hardcode the supported library types (`movie`,
`series`, `music`): adding a new vertical such as music videos would require a
new branch in the scanner, in the library service and in the web UI. The entity
model is already generic (`entity.type` is free text, `extension_data_json`
exists, top-level types are not restricted by a schema check), so the missing
piece is a plugin capability that describes a library type and classifies its
files.

## Decision

1. **New optional capability `library_type`.** A plugin advertises it in the
   initialize manifest and answers two JSON-RPC methods over the existing stdio
   contract:
   - `library_type_describe` returns the type descriptor: `type`,
     `content_type`, `entity_type`, display `name`, extension-data `namespace`,
     labels, accepted extensions and description.
   - `library_type_classify` receives a batch of local file facts (path, name,
     directory, sibling count, sibling base names when the directory is small,
     size, optional duration and tags) and
     returns one result per file with a `group_key` (versions of the same work),
     title/artist/album/year, confidence, optional external_ids and extra
     metadata. `external_ids` is restricted by the host to the declaring plugin's
     own source key (derived from its namespace); a plugin cannot inject another
     provider's identity.
   The host keeps ownership of filesystem walking, hashing, ffprobe, database
   writes, the queue, assets, artwork materialization and the UI. A plugin
   never touches the filesystem, the database or the network from a classify
   call.
2. **Plugin host and manifest support.** `pluginwire` defines the method names,
   capability name and DTOs; `pluginhost` exposes the capability through a
   generated facade bit (`library_type`) and a small adapter, so a host that
   advertises the capability type-asserts to `librarytype.Provider` while a
   plugin that does not advertise it keeps its existing method set.
   `pluginmgr` accepts `library_type` in manifests and exposes
   `LibraryTypes(ctx)` for running hosts, normalizing omitted type fields and
   skipping a broken plugin with a log line instead of hiding the other types.
3. **Type registry endpoint and registration.** `GET /api/v1/library/types`
   returns the core built-in descriptors (`movie` and `tv`) plus descriptors
   declared by enabled plugin hosts. A plugin may not reuse a core type or claim
   another plugin's namespace: the manager rejects descriptors whose `type` is
   reserved by the core, validates the slug, and requires the `namespace` to live
   under `plugin.<plugin-id>`. The descriptor list is cached per host and the
   `library_type_describe` call is bounded by the same timeout as the other pure
   plugin calls. The server registers every accepted plugin type with the
   library service, so `POST /api/v1/library` accepts it, and the web create form
   reads the endpoint instead of hardcoding movie/tv. The management contract
   `pluginapi.Manager` is unchanged; the server uses optional interfaces so
   existing fakes and management-only implementations keep working.
4. **Compatibility.** Manifests that do not advertise `library_type` remain
   valid and unchanged. A plugin that answers the capability is only trusted for
   the type it describes after the host validates the descriptor and its
   `type` is non-empty.

## Consequences

- A new library vertical can be added as a bundled or external plugin without a
  new scanner branch or a database migration; the next step wires the music
  video type and the generic scanner path onto this contract.
- Existing providers, capability masks and manifests are backward compatible;
  the generated facade now covers ten optional capabilities.
- A plugin that fails `library_type_describe`, returns a reserved core type or
  declares a namespace outside its own plugin namespace is omitted from the
  registry and the failure is logged; other plugins keep working.
- Authenticated type plugins still need the same manifest, checksum and
  permission rules of ADR-0062; the capability does not grant filesystem
  access.
- Related decisions: [ADR-0061](0061-a-provider-can-run-as-a-bundled-stdio-plugin.md),
  [ADR-0062](0062-plugin-management-permissions-and-third-party-plugins.md),
  [ADR-0030](0030-generic-top-types-library-and-search.md),
  [ADR-0057](0057-ask-the-provider-only-about-the-types-it-serves.md).
