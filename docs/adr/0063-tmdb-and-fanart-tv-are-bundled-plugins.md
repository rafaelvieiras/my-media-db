# ADR-0063 — TMDB and fanart.tv are bundled plugins and have no in-process implementation

- **Status:** accepted (2026-12-29)
- **Date:** 2026-12-29
- **Agenda:** plugin system, provider migration
- **Spec:** [03-architecture](../03-architecture.md), [07-enrichment-and-providers](../07-enrichment-and-providers.md)

## Context

ADR-0062 shipped plugin management, the Plugins page and in-app restart, but
left one bundled plugin behind a flag: TMDB still had an in-process client when
`MYMEDIADB_TMDB_PLUGIN` was unset, and `parseFallback` kept a second in-process
TMDB parser alive for cached payloads. fanart.tv was not a plugin at all: it
remained a legacy in-process provider configured from the Integrations screen
and registered in the search/codec lists only through `provedoresReais`.

That split had three costs. The same provider had two implementations whose
configuration paths could diverge; fanart.tv could not be enabled, disabled,
inspected or configured from the Plugins page; and the plugin wire contract had
no way to carry `provider.ArteProvider`, so an artwork-only provider could not
cross the process boundary at all. The owner asked for both providers to become
plugins and for the legacy code to go away.

## Decision

1. **Two bundled plugins, one process each.** TMDB and fanart.tv are compiled
   into the binary as `mymediadb plugin tmdb` and `mymediadb plugin fanarttv`.
   The plugin manager seeds two built-in rows (`tmdb`, `fanarttv`), both enabled
   on a fresh database; an existing row keeps its admin-managed enabled state
   and config while its manifest metadata is refreshed on boot (ADR-0062 rule).
   Because v0.36 seeded `tmdb` disabled by default, the first boot from a
   database without a `fanarttv` row enables a pre-existing disabled `tmdb`
   row once, so upgrading does not silently remove TMDB after the in-process
   fallback is gone; after both rows exist the database is the only lifecycle
   authority. `MYMEDIADB_TMDB_PLUGIN` is removed. Both built-ins declare
   `network` and `secrets` permissions and are visible/controllable on the
   Plugins page.
2. **Artwork crosses the wire.** Protocol 1 gains the `artwork` capability with
   two methods: `artwork` (`{ids, type, langs}` -> list of artwork items with
   `kind`, `url`, `lang`, `likes`, `disc_type`, `disc`, `season`) and
   `artwork_available` (-> `{available}`). The host facade exposes
   `provider.ArteProvider` and `provider.ArteProviderAtivo` only when the plugin
   advertises `artwork`; `ArtesDisponiveis` uses the bounded pure-call context
   and treats a failed call as unavailable. `internal/provider/fanartplugin`
   serves `internal/provider/fanarttv` over stdio, mirrors the live credential
   through `configure`, and redacts the API key from error messages before they
   cross the wire. The artwork inventory and sweep paths are unchanged: they
   still type-assert `provider.ArteProvider` on the registered providers.
3. **No in-process TMDB or fanart.tv in the server.** `provedoresReais` builds
   only the still-legacy providers (TheTVDB, MusicBrainz, AcoustID). TMDB and
   fanart.tv enter the search registry and the codec registry only through their
   plugin hosts. The `parseFallback` wrapper and the in-process TMDB/fanart
   codec fallbacks are deleted; the codec registry still reuses the exact plugin
   host instance registered for search and keeps the in-process TheTVDB codec
   fallback of ADR-0024. Search priority stays canonical: TMDB, TheTVDB,
   fanart.tv, MusicBrainz, AcoustID, then external plugins sorted by id. Fake
   provider mode remains fake-only and does not merge plugin providers.
4. **Credentials stay where they are.** The built-in manifests are still derived
   from the existing `integration.Descriptor` schemas (`tmdb` token/api_key;
   `fanarttv` api_key + `tipos` multi-selection). Their values stay in
   `integration_config` under the same slugs, resolved with environment
   precedence and pushed live through `configure` (ADR-0023, ADR-0056,
   ADR-0057). The legacy `/api/v1/integrations` registry drops fanart.tv and
   now registers only TheTVDB and AcoustID; `/dashboard/integrations` lists only
   those two, and old `/dashboard/integrations/tmdb` and
   `/dashboard/integrations/fanarttv` URLs redirect to the plugin detail page.
5. **Failure semantics are stated.** The plugin manager never aborts the boot
   when a built-in child fails; the row reports `error`, and the provider is
   absent from the shared registries until the child starts. Removing the
   in-process fallback means cached TMDB payload parsing and fanart artwork
   queries are unavailable while the corresponding plugin cannot answer;
   disabling a built-in plugin is an explicit admin decision. The plugin child
   keeps the existing bounded call timeout and TMDB pure-method cache, and
   ADR-0024's guarantee is read as "the cache survives; reading it uses the
   configured plugin, without a second in-process implementation".

## Consequences

- Both first-party providers have one implementation and one lifecycle
  (enable/disable, restart, config, status) on the Plugins page.
- fanart.tv gains a real plugin boundary: its availability check and inventory
  calls are bounded by `pluginhost` call timeouts, and the API key is redacted
  from wire errors.
- A broken or disabled bundled plugin makes its provider unavailable instead of
  silently falling back in-process. The admin sees the failure on the Plugins
  page and in `GET /api/v1/plugins`; restoring the child requires no container
  recreate.
- Two child processes run by default (~10–15 MB RSS each including the Go
  runtime), plus one more per enabled external plugin.
- Supersedes/amends: ADR-0061 decision items 4–6 (flag default, in-process codec
  fallback, parse fallback); ADR-0062 decision items 1, 2, 6, 7 and 8 where
  they assumed a single built-in (`tmdb`), the `MYMEDIADB_TMDB_PLUGIN`
  bootstrap seed, and legacy fanart.tv integration; ADR-0024 where
  `tmdb`/`fanarttv` were parser-only providers always registered in-process
  (now their plugin children must be running for cached payload parsing and
  artwork, respectively). The security posture, manifest schema, checksum pin,
  permissions and in-app restart of ADR-0062 are unchanged.
- Out of scope: migrating TheTVDB/MusicBrainz/AcoustID to plugins, OS-level
  sandboxing, signatures/catalog, hot-swap without restart, and changing the
  fanart.tv artwork API behavior.
- Related: [ADR-0023](0023-integration-config-through-the-ui-wins-over-env.md),
  [ADR-0024](0024-external-cache-survives-without-a-live-provider.md),
  [ADR-0056](0056-the-environment-wins-and-the-credential-is-live.md),
  [ADR-0057](0057-ask-the-provider-only-about-the-types-it-serves.md),
  [ADR-0061](0061-a-provider-can-run-as-a-bundled-stdio-plugin.md),
  [ADR-0062](0062-plugin-management-permissions-and-third-party-plugins.md).
